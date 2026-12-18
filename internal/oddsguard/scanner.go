package oddsguard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Opportunity struct {
	Symbol              string  `json:"symbol"`
	Venue               string  `json:"venue"`
	MarkPriceUSD        float64 `json:"mark_price_usd,omitempty"`
	ReferenceSpotUSD    float64 `json:"reference_spot_usd,omitempty"`
	FundingRate8hBps    float64 `json:"funding_rate_8h_bps"`
	AnnualizedCarryPct  float64 `json:"annualized_carry_pct"`
	ImpliedEventProbPct float64 `json:"implied_event_prob_pct"`
	DislocationBps      float64 `json:"dislocation_bps"`
	RecommendedStance   string  `json:"recommended_stance"`
	MaxEquityRiskCapPct float64 `json:"max_equity_risk_cap_pct"`
	Notes               string  `json:"notes,omitempty"`
}

type PredictionMarket struct {
	MarketID    string `json:"market_id"`
	Question    string `json:"question"`
	Description string `json:"description"`
	MarketType  string `json:"market_type"`
	Venue       string `json:"venue"`
}

type Report struct {
	Query             string             `json:"query"`
	DataSource        string             `json:"data_source"`
	Opportunities     []Opportunity      `json:"opportunities"`
	PredictionMarkets []PredictionMarket `json:"prediction_markets,omitempty"`
	RiskGuardPolicy   string             `json:"risk_guard_policy"`
	GeneratedAtUTC    string             `json:"generated_at_utc"`
}

type Scanner struct {
	enabled    bool
	httpClient *http.Client
}

func NewScanner(enableLivePublicFetch bool) *Scanner {
	return &Scanner{
		enabled:    enableLivePublicFetch,
		httpClient: &http.Client{Timeout: 3800 * time.Millisecond},
	}
}

func (s *Scanner) Scan(ctx context.Context, query string) Report {
	q := strings.TrimSpace(query)
	if q == "" {
		q = "crypto"
	}

	if s.enabled {
		if liveOpps, preds, sources := s.scanLiveCrossVenue(ctx, q); len(liveOpps) > 0 {
			return Report{
				Query:             q,
				DataSource:        strings.Join(sources, "+"),
				Opportunities:     liveOpps,
				PredictionMarkets: preds,
				RiskGuardPolicy:   "Max 2.0% equity risk per leg, mandatory invalidation stop, quarantine venues with >250 bps stale-mark divergence.",
				GeneratedAtUTC:    time.Now().UTC().Format(time.RFC3339),
			}
		}
	}

	return Report{
		Query:      q,
		DataSource: "offline_reference_snapshot",
		Opportunities: []Opportunity{
			{
				Symbol:              "BTC-USDC",
				Venue:               "Reference Perp + Spot Composite",
				MarkPriceUSD:        44594.00,
				ReferenceSpotUSD:    44554.44,
				FundingRate8hBps:    1.00,
				AnnualizedCarryPct:  10.95,
				ImpliedEventProbPct: 61.5,
				DislocationBps:      8.9,
				RecommendedStance:   "SHORT_PERP_LONG_SPOT_CARRY",
				MaxEquityRiskCapPct: 2.0,
				Notes:               "Offline reference snapshot (enable live public scanner for real-time cross-exchange feeds).",
			},
			{
				Symbol:              "SOL-USDC",
				Venue:               "Reference Perp + Spot Composite",
				MarkPriceUSD:        55.29,
				ReferenceSpotUSD:    55.25,
				FundingRate8hBps:    1.00,
				AnnualizedCarryPct:  10.95,
				ImpliedEventProbPct: 54.0,
				DislocationBps:      7.2,
				RecommendedStance:   "DELTA_NEUTRAL_BASIS_HARVEST",
				MaxEquityRiskCapPct: 1.5,
			},
			{
				Symbol:              "NVDA-USDC",
				Venue:               "Synthetic Equity Perp Reference",
				MarkPriceUSD:        134.12,
				ReferenceSpotUSD:    134.12,
				FundingRate8hBps:    0.50,
				AnnualizedCarryPct:  5.48,
				ImpliedEventProbPct: 67.0,
				DislocationBps:      0.0,
				RecommendedStance:   "CAPPED_COLLAR_HOLD",
				MaxEquityRiskCapPct: 1.5,
			},
		},
		RiskGuardPolicy: "Max 2.0% equity risk per leg, mandatory invalidation stop, zero unhedged >3x leverage.",
		GeneratedAtUTC:  time.Now().UTC().Format(time.RFC3339),
	}
}

type hlPerpRow struct {
	Symbol       string
	MarkPx       float64
	OraclePx     float64
	Funding8hBps float64
	OpenInterest float64
}

type ex1024Row struct {
	Market       string
	Base         string
	MarkPx       float64
	IndexPx      float64
	Funding8hBps float64
}

func (s *Scanner) scanLiveCrossVenue(ctx context.Context, query string) ([]Opportunity, []PredictionMarket, []string) {
	var (
		wg       sync.WaitGroup
		hlMap    map[string]hlPerpRow
		cbSpot   map[string]float64
		exMap    map[string]ex1024Row
		preds    []PredictionMarket
	)

	wg.Add(4)
	go func() {
		defer wg.Done()
		hlMap = s.fetchHyperliquidPerps(ctx)
	}()
	go func() {
		defer wg.Done()
		cbSpot = s.fetchCoinbaseSpotUSD(ctx)
	}()
	go func() {
		defer wg.Done()
		exMap = s.fetch1024FundingRates(ctx)
	}()
	go func() {
		defer wg.Done()
		preds = s.fetch1024TrendingPredictions(ctx)
	}()
	wg.Wait()

	var sources []string
	if len(hlMap) > 0 {
		sources = append(sources, "hyperliquid_live_perp")
	}
	if len(cbSpot) > 0 {
		sources = append(sources, "coinbase_live_spot")
	}
	if len(exMap) > 0 {
		sources = append(sources, "1024ex_live_public")
	}
	if len(sources) == 0 {
		return nil, nil, nil
	}

	lq := strings.ToLower(strings.TrimSpace(query))
	isGeneralCrypto := lq == "" || lq == "crypto" || lq == "crypto-macro" || lq == "all" || lq == "perp" || lq == "funding"
	isEquities := lq == "equity" || lq == "equities" || lq == "stocks" || lq == "ai"

	majorFocus := map[string]bool{
		"BTC": true, "ETH": true, "SOL": true, "HYPE": true, "DOGE": true,
		"SUI": true, "AVAX": true, "LINK": true, "AAVE": true, "XRP": true,
	}
	equityFocus := map[string]bool{
		"NVDA": true, "TSLA": true, "AAPL": true, "AMD": true, "MSFT": true, "AMZN": true, "META": true, "GOOGL": true,
	}

	candidates := make([]Opportunity, 0, 24)

	// 1. Evaluate live Hyperliquid Perps cross-checked against Coinbase Spot & Oracle prices.
	if !isEquities {
		for sym, hl := range hlMap {
			if !isGeneralCrypto && lq != "extremes" && !strings.Contains(strings.ToLower(sym), lq) {
				continue
			}
			// Filter out illiquid micro-caps on broad queries unless extreme funding AND meaningful OI.
			notionalOI := hl.OpenInterest * hl.MarkPx
			if isGeneralCrypto && !majorFocus[sym] && notionalOI < 15000000 {
				continue
			}
			if lq == "extremes" && notionalOI < 2000000 {
				continue
			}

			refSpot := hl.OraclePx
			venueLabel := "Hyperliquid Live Perp"
			if cb, ok := cbSpot[sym]; ok && cb > 0 {
				refSpot = cb
				venueLabel = "Hyperliquid Perp vs Coinbase Spot"
			}
			basisBps := 0.0
			if refSpot > 0 {
				basisBps = math.Round(((hl.MarkPx-refSpot)/refSpot)*10000.0*10) / 10
			}
			annCarry := math.Round(math.Abs(hl.Funding8hBps)*3.0*365.0/100.0*100) / 100

			// Also check if 1024EX has a stale/divergent mark price on the same symbol!
			notes := fmt.Sprintf("Live mark %s vs spot/oracle %s (OI $%.2fM).", fmtUSD(hl.MarkPx), fmtUSD(refSpot), notionalOI/1e6)
			disloc := math.Abs(basisBps)
			stance := classifyStance(hl.Funding8hBps, basisBps)
			riskCap := 2.0
			if ex, ok := exMap[sym+"-USDC"]; ok && ex.MarkPx > 0 && refSpot > 0 {
				exSpreadBps := math.Round(((ex.MarkPx-refSpot)/refSpot)*10000.0*10) / 10
				if math.Abs(exSpreadBps) > 150 {
					notes = fmt.Sprintf("%s Cross-venue alert: 1024EX %s mark (%s) is %+.0f bps off spot (%s); avoid stale-book market orders.",
						notes, ex.Market, fmtUSD(ex.MarkPx), exSpreadBps, fmtUSD(refSpot))
					disloc = math.Max(disloc, math.Min(math.Abs(exSpreadBps), 999.0))
				}
			}
			if math.Abs(hl.Funding8hBps) > 4.0 {
				riskCap = 1.5
			}

			impliedProb := math.Round(clampFloat(50.0+hl.Funding8hBps*3.2+(basisBps*0.15), 18.0, 88.0)*10) / 10
			candidates = append(candidates, Opportunity{
				Symbol:              sym + "-USDC",
				Venue:               venueLabel,
				MarkPriceUSD:        roundSig(hl.MarkPx),
				ReferenceSpotUSD:    roundSig(refSpot),
				FundingRate8hBps:    hl.Funding8hBps,
				AnnualizedCarryPct:  annCarry,
				ImpliedEventProbPct: impliedProb,
				DislocationBps:      math.Round(disloc*10) / 10,
				RecommendedStance:   stance,
				MaxEquityRiskCapPct: riskCap,
				Notes:               notes,
			})
		}
	}

	// 2. Include 1024EX synthetic equity perps (or explicit 1024EX ticker queries like NVDA, AAPL, TSLA).
	for mkt, ex := range exMap {
		if isEquities && !equityFocus[ex.Base] {
			continue
		}
		if !isEquities {
			if isGeneralCrypto || lq == "extremes" {
				// If Hyperliquid didn't run, fall back to majors from 1024EX.
				if len(hlMap) > 0 || !majorFocus[ex.Base] {
					continue
				}
			} else if !strings.Contains(strings.ToLower(mkt), lq) {
				continue
			}
		}
		if _, already := hlMap[ex.Base]; already && !isEquities {
			continue
		}
		refPx := ex.IndexPx
		if cb, ok := cbSpot[ex.Base]; ok && cb > 0 {
			refPx = cb
		}
		basisBps := 0.0
		if refPx > 0 {
			basisBps = math.Round(((ex.MarkPx-refPx)/refPx)*10000.0*10) / 10
		}
		annCarry := math.Round(math.Abs(ex.Funding8hBps)*3.0*365.0/100.0*100) / 100
		stance := classifyStance(ex.Funding8hBps, basisBps)
		riskCap := 1.5
		notes := fmt.Sprintf("1024EX public perp mark %s, 8h funding %.2f bps.", fmtUSD(ex.MarkPx), ex.Funding8hBps)
		if math.Abs(basisBps) > 250 {
			stance = "QUARANTINE_STALE_MARK_DIVERGENCE"
			riskCap = 0.0
			notes = fmt.Sprintf("Mark price (%s) diverges %+.1f bps from live spot (%s); execution blocked by risk guard.", fmtUSD(ex.MarkPx), basisBps, fmtUSD(refPx))
		}

		candidates = append(candidates, Opportunity{
			Symbol:              mkt,
			Venue:               "1024EX Public Perp Feed",
			MarkPriceUSD:        roundSig(ex.MarkPx),
			ReferenceSpotUSD:    roundSig(refPx),
			FundingRate8hBps:    ex.Funding8hBps,
			AnnualizedCarryPct:  annCarry,
			ImpliedEventProbPct: math.Round(clampFloat(50.0+ex.Funding8hBps*3.0, 25.0, 82.0)*10) / 10,
			DislocationBps:      math.Round(math.Abs(basisBps)*10) / 10,
			RecommendedStance:   stance,
			MaxEquityRiskCapPct: riskCap,
			Notes:               notes,
		})
	}

	if len(candidates) == 0 {
		return nil, preds, sources
	}

	// Sort deterministically: prioritize exact query matches and major liquid assets + high funding carry.
	sort.SliceStable(candidates, func(i, j int) bool {
		scoreI := math.Abs(candidates[i].FundingRate8hBps)*12.0 + math.Min(candidates[i].DislocationBps, 120.0)*0.2
		scoreJ := math.Abs(candidates[j].FundingRate8hBps)*12.0 + math.Min(candidates[j].DislocationBps, 120.0)*0.2
		baseI := strings.TrimSuffix(candidates[i].Symbol, "-USDC")
		baseJ := strings.TrimSuffix(candidates[j].Symbol, "-USDC")
		if isGeneralCrypto {
			if baseI == "BTC" || baseI == "ETH" || baseI == "SOL" {
				scoreI += 25.0
			}
			if baseJ == "BTC" || baseJ == "ETH" || baseJ == "SOL" {
				scoreJ += 25.0
			}
		}
		return scoreI > scoreJ
	})

	limit := 5
	if len(candidates) < limit {
		limit = len(candidates)
	}
	return candidates[:limit], preds, sources
}

func (s *Scanner) fetchHyperliquidPerps(ctx context.Context) map[string]hlPerpRow {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.hyperliquid.xyz/info", bytes.NewReader([]byte(`{"type":"metaAndAssetCtxs"}`)))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "PactDesk-OddsGuard/1.0")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil
	}
	var root []json.RawMessage
	if json.Unmarshal(raw, &root) != nil || len(root) < 2 {
		return nil
	}
	var meta struct {
		Universe []struct {
			Name string `json:"name"`
		} `json:"universe"`
	}
	var ctxs []map[string]any
	if json.Unmarshal(root[0], &meta) != nil || json.Unmarshal(root[1], &ctxs) != nil {
		return nil
	}
	out := make(map[string]hlPerpRow, len(meta.Universe))
	for i := 0; i < len(meta.Universe) && i < len(ctxs); i++ {
		name := strings.TrimSpace(meta.Universe[i].Name)
		if name == "" {
			continue
		}
		mark := floatField(ctxs[i], "markPx")
		if mark <= 0 {
			continue
		}
		oracle := floatField(ctxs[i], "oraclePx")
		f1h := floatField(ctxs[i], "funding")
		oi := floatField(ctxs[i], "openInterest")
		out[name] = hlPerpRow{
			Symbol:       name,
			MarkPx:       mark,
			OraclePx:     oracle,
			Funding8hBps: math.Round(f1h*8.0*10000.0*100) / 100,
			OpenInterest: oi,
		}
	}
	return out
}

func (s *Scanner) fetchCoinbaseSpotUSD(ctx context.Context) map[string]float64 {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.coinbase.com/v2/exchange-rates?currency=USD", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "PactDesk-OddsGuard/1.0")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil
	}
	var env struct {
		Data struct {
			Rates map[string]string `json:"rates"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &env) != nil || len(env.Data.Rates) == 0 {
		return nil
	}
	out := make(map[string]float64, 32)
	for _, sym := range []string{"BTC", "ETH", "SOL", "DOGE", "AVAX", "LINK", "AAVE", "SUI", "XRP", "UNI", "NEAR", "ARB", "OP"} {
		if rateStr, ok := env.Data.Rates[sym]; ok {
			if perUSD, err := strconv.ParseFloat(rateStr, 64); err == nil && perUSD > 0 {
				out[sym] = 1.0 / perUSD
			}
		}
	}
	return out
}

func (s *Scanner) fetch1024FundingRates(ctx context.Context) map[string]ex1024Row {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api-mainnet.1024ex.com/api/v1/perp/funding-rates", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "PactDesk-OddsGuard/1.0")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil
	}
	var env struct {
		Success bool             `json:"success"`
		Data    []map[string]any `json:"data"`
	}
	if json.Unmarshal(raw, &env) != nil || !env.Success {
		return nil
	}
	out := make(map[string]ex1024Row, len(env.Data))
	for _, m := range env.Data {
		mkt := stringField(m, "market", "symbol")
		if mkt == "" {
			continue
		}
		base := strings.Split(mkt, "-")[0]
		fr := floatField(m, "fundingRate", "funding_rate")
		out[mkt] = ex1024Row{
			Market:       mkt,
			Base:         base,
			MarkPx:       floatField(m, "markPrice"),
			IndexPx:      floatField(m, "indexPrice"),
			Funding8hBps: math.Round(fr*10000.0*100) / 100,
		}
	}
	return out
}

func (s *Scanner) fetch1024TrendingPredictions(ctx context.Context) []PredictionMarket {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api-mainnet.1024ex.com/api/v1/prediction/markets/trending", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "PactDesk-OddsGuard/1.0")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return nil
	}
	var env struct {
		Success bool             `json:"success"`
		Data    []map[string]any `json:"data"`
	}
	if json.Unmarshal(raw, &env) != nil || !env.Success {
		return nil
	}
	out := make([]PredictionMarket, 0, 3)
	for _, item := range env.Data {
		q := strings.ReplaceAll(stringField(item, "question", "title"), "\u2014", "-")
		desc := strings.ReplaceAll(stringField(item, "description"), "\u2014", "-")
		if q == "" && desc == "" {
			continue
		}
		if len(desc) > 160 {
			desc = desc[:157] + "..."
		}
		out = append(out, PredictionMarket{
			MarketID:    stringField(item, "marketId", "id"),
			Question:    q,
			Description: desc,
			MarketType:  stringField(item, "marketType"),
			Venue:       "1024EX Prediction Market",
		})
		if len(out) >= 3 {
			break
		}
	}
	return out
}

func classifyStance(funding8hBps, basisBps float64) string {
	switch {
	case math.Abs(basisBps) > 250:
		return "QUARANTINE_STALE_MARK_DIVERGENCE"
	case funding8hBps >= 1.5:
		return "SHORT_PERP_LONG_SPOT_CARRY"
	case funding8hBps <= -1.5:
		return "LONG_PERP_FUNDING_CAPTURE"
	case funding8hBps > 0:
		return "DELTA_NEUTRAL_BASIS_HARVEST"
	default:
		return "CAPPED_NEUTRAL_OBSERVE"
	}
}

func fmtUSD(v float64) string {
	if v >= 1.0 {
		return fmt.Sprintf("$%.2f", v)
	}
	return fmt.Sprintf("$%.5f", v)
}

func roundSig(v float64) float64 {
	if v >= 10 {
		return math.Round(v*100) / 100
	}
	return math.Round(v*100000) / 100000
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func stringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func floatField(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			return v
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				return f
			}
		}
	}
	return 0
}

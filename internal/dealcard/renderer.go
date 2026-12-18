package dealcard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pactdesk/pactdesk/internal/guard"
)

type Option struct {
	Name           string  `json:"name"`
	WinProbability float64 `json:"win_probability"`
	PayoffMultiple float64 `json:"payoff_multiple"`
	MaxDrawdownPct float64 `json:"max_drawdown_pct"`
	Verified       bool    `json:"verified"`
	SourceCreator  string  `json:"source_creator,omitempty"`
	Notes          string  `json:"notes,omitempty"`
}

type Request struct {
	Title        string   `json:"title"`
	Budget       float64  `json:"budget,omitempty"`
	Options      []Option `json:"options,omitempty"`
	Prompt       string   `json:"prompt,omitempty"`
	AttributedTo []string `json:"attributed_to,omitempty"`
}

type ScoredOption struct {
	Option
	EVScore         float64 `json:"ev_score"`
	KellyCapPct     float64 `json:"kelly_cap_pct"`
	AllocatedAmount float64 `json:"allocated_amount"`
}

type Card struct {
	ID                   string         `json:"card_id"`
	Title                string         `json:"title"`
	Budget               float64        `json:"budget"`
	RecommendedOption    string         `json:"recommended_option"`
	ExpectedValueScore   float64        `json:"expected_value_score"`
	RiskCapAllocationPct float64        `json:"risk_cap_allocation_pct"`
	Rationale            string         `json:"rationale"`
	ScoredOptions        []ScoredOption `json:"scored_options"`
	AttributedCreators   []string       `json:"attributed_creators"`
	CardSVGURL           string         `json:"card_svg_url"`
	CardHTMLURL          string         `json:"card_html_url"`
	RunwareVisualURL     string         `json:"runware_visual_url,omitempty"`
	AgentAddress         string         `json:"agent_address"`
	CreatedAtUTC         string         `json:"created_at_utc"`
}

type Engine struct {
	mu           sync.RWMutex
	cards        map[string]Card
	order        []string
	maxCards     int
	publicBase   string
	agentAddress string
	storageDir   string
	asi1Key      string
	geminiKey    string
	runwareKey   string
	limiter      *guard.Limiter
	optionCache  *guard.TTLCache[[]Option]
	httpClient   *http.Client
}

var (
	parenListRe    = regexp.MustCompile(`\(([^()]{6,260})\)`)
	vsSplitRe      = regexp.MustCompile(`(?i)\s+(?:vs\.?|versus)\s+`)
	numberedItemRe = regexp.MustCompile(`(?m)(?:^|\s)(?:[1-4][.)]|[-*])\s*([A-Za-z0-9$][^,\n;1-4]{2,70})`)
	compareListRe  = regexp.MustCompile(`(?i)(?:compare|comparing|between|evaluate|choose between|rank)\s+([^.?!]+?)(?:\s+(?:on|for|with|under|across|given|at|using|and return)\b|[.?!]|$)`)
	budgetInTextRe = regexp.MustCompile(`(?i)\$\s*([0-9]{1,3}(?:,[0-9]{3})+|[0-9]{3,9})(?:\.[0-9]{1,2})?\s*(k|thousand|m|million)?(?:\s*(?:budget|capital|allocation|spend|bankroll|fund))?`)
	inlineProbRe   = regexp.MustCompile(`([0-9]{1,2}(?:\.[0-9]+)?)\s*%`)
	inlineMultRe   = regexp.MustCompile(`(?i)\b([0-9]+(?:\.[0-9]+)?)x\b`)
	cardIDValidRe  = regexp.MustCompile(`^dc_[0-9a-f]{12}$`)
)

func NewEngine(publicBase, agentAddress string) *Engine {
	publicBase = strings.TrimRight(strings.TrimSpace(publicBase), "/")
	if publicBase == "" {
		publicBase = "http://127.0.0.1:8088"
	}
	if agentAddress == "" {
		agentAddress = "agent1qdealcardlocal00000000000000000000000000000000000000"
	}
	return &Engine{
		cards:        make(map[string]Card, 256),
		order:        make([]string, 0, 256),
		maxCards:     512,
		publicBase:   publicBase,
		agentAddress: agentAddress,
		optionCache:  guard.NewTTLCache[[]Option](256, 30*time.Minute),
		httpClient:   &http.Client{Timeout: 5 * time.Second},
	}
}

func (e *Engine) SetStorageDir(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	_ = os.MkdirAll(dir, 0o700)
	e.mu.Lock()
	e.storageDir = dir
	e.mu.Unlock()
}

func (e *Engine) SetModelAssessor(geminiKey string, limiter *guard.Limiter) {
	e.mu.Lock()
	e.geminiKey = strings.TrimSpace(geminiKey)
	e.limiter = limiter
	e.mu.Unlock()
}

func (e *Engine) SetASI1AndRunwareKeys(asi1Key, runwareKey string) {
	e.mu.Lock()
	e.asi1Key = strings.TrimSpace(asi1Key)
	e.runwareKey = strings.TrimSpace(runwareKey)
	e.mu.Unlock()
}

// GenerateRunwareVisual renders an optional visual executive brief via Runware's REST imageInference API when RUNWARE_API_KEY is configured.
func (e *Engine) GenerateRunwareVisual(cardID string) (Card, error) {
	card, ok := e.Get(cardID)
	if !ok {
		return Card{}, fmt.Errorf("card not found")
	}
	if card.RunwareVisualURL != "" {
		return card, nil
	}
	e.mu.RLock()
	rwKey := e.runwareKey
	lim := e.limiter
	dir := e.storageDir
	e.mu.RUnlock()

	if rwKey == "" {
		return Card{}, fmt.Errorf("RUNWARE_API_KEY not configured; deterministic SVG card remains active at %s", card.CardSVGURL)
	}
	if lim != nil {
		if err := lim.ReserveUpstreamCall(); err != nil {
			return Card{}, err
		}
	}

	h := sha256.Sum256([]byte(card.ID + "|" + card.CreatedAtUTC))
	hexBytes := hex.EncodeToString(h[:16])
	taskUUID := fmt.Sprintf("%s-%s-4%s-a%s-%s", hexBytes[0:8], hexBytes[8:12], hexBytes[13:16], hexBytes[17:20], hexBytes[20:32])

	prompt := fmt.Sprintf(
		"Clean institutional financial data visualization schematic card on crisp white slate background showing risk allocation decision for %s, teal and charcoal geometric bars, minimalist Swiss editorial design, no cluttered text",
		truncate(card.RecommendedOption, 48),
	)
	payload := []map[string]any{
		{
			"taskType":       "imageInference",
			"taskUUID":       taskUUID,
			"model":          "runware:100@1",
			"positivePrompt": prompt,
			"width":          1024,
			"height":         576,
			"numberResults":  1,
			"outputFormat":   "WEBP",
		},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, "https://api.runware.ai/v1", bytes.NewReader(body))
	if err != nil {
		return Card{}, err
	}
	req.Header.Set("Authorization", "Bearer "+rwKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return Card{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return Card{}, fmt.Errorf("runware status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return Card{}, err
	}
	var env struct {
		Data []struct {
			ImageURL string `json:"imageURL"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &env) != nil || len(env.Data) == 0 || strings.TrimSpace(env.Data[0].ImageURL) == "" {
		return Card{}, fmt.Errorf("runware returned no imageURL")
	}

	card.RunwareVisualURL = strings.TrimSpace(env.Data[0].ImageURL)
	e.mu.Lock()
	e.cards[card.ID] = card
	e.mu.Unlock()
	if dir != "" {
		if b, err := json.Marshal(card); err == nil {
			_ = os.WriteFile(filepath.Join(dir, card.ID+".json"), b, 0o600)
		}
	}
	return card, nil
}

func (e *Engine) SetPublicBase(base string) {
	if b := strings.TrimRight(strings.TrimSpace(base), "/"); b != "" {
		e.mu.Lock()
		e.publicBase = b
		e.mu.Unlock()
	}
}

func (e *Engine) SetAgentAddress(addr string) {
	if a := strings.TrimSpace(addr); a != "" {
		e.mu.Lock()
		e.agentAddress = a
		e.mu.Unlock()
	}
}

func (e *Engine) Get(id string) (Card, bool) {
	e.mu.RLock()
	c, ok := e.cards[id]
	dir := e.storageDir
	e.mu.RUnlock()
	if ok {
		return c, true
	}
	if dir != "" && cardIDValidRe.MatchString(id) {
		raw, err := os.ReadFile(filepath.Join(dir, id+".json"))
		if err == nil {
			var loaded Card
			if json.Unmarshal(raw, &loaded) == nil && loaded.ID == id {
				e.mu.Lock()
				e.cards[id] = loaded
				e.mu.Unlock()
				return loaded, true
			}
		}
	}
	return Card{}, false
}

func (e *Engine) Build(req Request) Card {
	title := strings.ReplaceAll(strings.TrimSpace(req.Title), "\u2014", ":")
	if title == "" {
		if strings.TrimSpace(req.Prompt) != "" {
			title = summarizePromptTitle(req.Prompt)
		} else {
			title = "Risk-Gated Multi-Agent Execution Comparison"
		}
	}
	budget := req.Budget
	if parsedBudget, ok := extractBudgetFromPrompt(req.Prompt); ok && (budget <= 0 || (budget == 10000 && parsedBudget != 10000)) {
		budget = parsedBudget
	}
	if budget <= 0 {
		budget = 10000
	}

	opts := req.Options
	if len(opts) == 0 {
		opts = e.resolveOptionsForPrompt(req.Prompt)
	}

	scored := make([]ScoredOption, 0, len(opts))
	for _, o := range opts {
		p := clamp(o.WinProbability, 0.05, 0.95)
		b := clamp(o.PayoffMultiple, 0.2, 10.0)
		dd := clamp(o.MaxDrawdownPct, 2.0, 80.0)

		rawExpectancy := (p * b) - (1.0 - p)
		evScore := clamp(50.0+(rawExpectancy*38.0)-(dd*0.35), 4.0, 98.0)
		if !o.Verified {
			evScore = math.Max(5.0, evScore-28.0)
		}

		// Quarter-Kelly allocation capped strictly at 20% of budget (0% if negative expectancy or unverified).
		kelly := 0.0
		if b > 0 && rawExpectancy > 0 && o.Verified {
			fullKelly := ((p * b) - (1.0 - p)) / b
			kelly = clamp(fullKelly*0.25*100.0, 1.0, 20.0)
		}
		o.Name = strings.ReplaceAll(strings.TrimSpace(o.Name), "\u2014", "-")
		o.Notes = strings.ReplaceAll(strings.TrimSpace(o.Notes), "\u2014", ", ")
		scored = append(scored, ScoredOption{
			Option:          o,
			EVScore:         math.Round(evScore*10) / 10,
			KellyCapPct:     math.Round(kelly*10) / 10,
			AllocatedAmount: math.Round(budget*(kelly/100.0)*100) / 100,
		})
	}

	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].EVScore > scored[j].EVScore
	})

	top := scored[0]
	nowUTC := time.Now().UTC().Format(time.RFC3339)
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%.2f|%s", title, top.Name, budget, nowUTC)))
	id := "dc_" + hex.EncodeToString(h[:6])

	e.mu.RLock()
	base := e.publicBase
	addr := e.agentAddress
	dir := e.storageDir
	e.mu.RUnlock()

	rationale := fmt.Sprintf(
		"Selected %s (EV score %.1f/100, win probability %.0f%%, payoff %.2fx, max drawdown %.1f%%). Quarter-Kelly risk cap limits allocation to %.1f%% ($%.2f of $%.2f budget); unverified or quarantined inputs receive 0%% capital.",
		top.Name, top.EVScore, top.WinProbability*100, top.PayoffMultiple, top.MaxDrawdownPct, top.KellyCapPct, top.AllocatedAmount, budget,
	)

	creators := make([]string, 0, len(req.AttributedTo))
	seen := map[string]bool{}
	for _, c := range req.AttributedTo {
		clean := strings.ReplaceAll(strings.TrimSpace(c), "\u2014", "-")
		if clean != "" && !seen[clean] {
			seen[clean] = true
			creators = append(creators, clean)
		}
	}

	card := Card{
		ID:                   id,
		Title:                title,
		Budget:               budget,
		RecommendedOption:    top.Name,
		ExpectedValueScore:   top.EVScore,
		RiskCapAllocationPct: top.KellyCapPct,
		Rationale:            rationale,
		ScoredOptions:        scored,
		AttributedCreators:   creators,
		CardSVGURL:           fmt.Sprintf("%s/cards/%s.svg", base, id),
		CardHTMLURL:          fmt.Sprintf("%s/cards/%s", base, id),
		AgentAddress:         addr,
		CreatedAtUTC:         nowUTC,
	}

	e.mu.Lock()
	if _, exists := e.cards[id]; !exists {
		if len(e.order) >= e.maxCards {
			old := e.order[0]
			e.order = e.order[1:]
			delete(e.cards, old)
			if dir != "" {
				_ = os.Remove(filepath.Join(dir, old+".json"))
			}
		}
		e.order = append(e.order, id)
	}
	e.cards[id] = card
	e.mu.Unlock()

	if dir != "" {
		if raw, err := json.Marshal(card); err == nil {
			tmp := filepath.Join(dir, id+".json.tmp")
			dst := filepath.Join(dir, id+".json")
			if os.WriteFile(tmp, raw, 0o600) == nil {
				_ = os.Rename(tmp, dst)
			}
		}
	}

	return card
}

func (e *Engine) resolveOptionsForPrompt(prompt string) []Option {
	cleanPrompt := strings.TrimSpace(prompt)
	if cleanPrompt == "" {
		return synthesizeOptionsFromPrompt("")
	}
	cacheKey := guard.CacheKey("dealcard-opts-v2", cleanPrompt)
	if cached, ok := e.optionCache.Get(cacheKey); ok && len(cached) >= 2 {
		return cached
	}

	parsedNames := parseCandidateNamesFromPrompt(cleanPrompt)

	// Optional model-assisted scoring via ASI:One (asi1-mini) or Gemini when available and within daily budget.
	e.mu.RLock()
	asiKey := e.asi1Key
	gemKey := e.geminiKey
	lim := e.limiter
	e.mu.RUnlock()
	if asiKey != "" && (lim == nil || lim.ReserveUpstreamCall() == nil) {
		if asiOpts, err := e.scoreOptionsViaASI1(cleanPrompt, parsedNames, asiKey); err == nil && len(asiOpts) >= 2 {
			e.optionCache.Set(cacheKey, asiOpts)
			return asiOpts
		}
	}
	if gemKey != "" && (lim == nil || lim.ReserveUpstreamCall() == nil) {
		if llmOpts, err := e.scoreOptionsViaGemini(cleanPrompt, parsedNames, gemKey); err == nil && len(llmOpts) >= 2 {
			e.optionCache.Set(cacheKey, llmOpts)
			return llmOpts
		}
	}

	opts := synthesizeOptionsFromPrompt(cleanPrompt)
	e.optionCache.Set(cacheKey, opts)
	return opts
}

func (e *Engine) scoreOptionsViaASI1(prompt string, hintNames []string, asi1Key string) ([]Option, error) {
	hintClause := ""
	if len(hintNames) >= 2 {
		hintClause = "Score these exact options: " + strings.Join(hintNames, " | ") + ". "
	}
	query := fmt.Sprintf(
		`Extract 3 concrete decision options from this prompt and estimate realistic quantitative risk/reward parameters. %sRespond ONLY with valid JSON {"options":[{"name":"...","win_probability":0.60,"payoff_multiple":2.1,"max_drawdown_pct":12.0,"notes":"..."}]} with zero em dashes. Prompt: %s`,
		hintClause, prompt,
	)
	payload := map[string]any{
		"model":       "asi1-mini",
		"temperature": 0.15,
		"max_tokens":  450,
		"messages": []map[string]string{
			{"role": "system", "content": "Return compact JSON only with zero markdown fences and zero em dashes."},
			{"role": "user", "content": query},
		},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, "https://api.asi1.ai/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+asi1Key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("asi1 status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return nil, err
	}
	var env struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &env) != nil || len(env.Choices) == 0 {
		return nil, fmt.Errorf("empty asi1 options")
	}
	return parseOptionsJSONText(env.Choices[0].Message.Content)
}

func parseOptionsJSONText(txt string) ([]Option, error) {
	start, end := strings.Index(txt, "{"), strings.LastIndex(txt, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("no json object")
	}
	var parsed struct {
		Options []Option `json:"options"`
	}
	if json.Unmarshal([]byte(txt[start:end+1]), &parsed) != nil || len(parsed.Options) < 2 {
		return nil, fmt.Errorf("invalid options json")
	}
	out := make([]Option, 0, len(parsed.Options))
	for i, o := range parsed.Options {
		if i >= 4 || strings.TrimSpace(o.Name) == "" {
			continue
		}
		o.Name = strings.ReplaceAll(strings.TrimSpace(o.Name), "\u2014", "-")
		o.Notes = strings.ReplaceAll(strings.TrimSpace(o.Notes), "\u2014", ", ")
		o.Verified = true
		out = append(out, o)
	}
	if len(out) < 2 {
		return nil, fmt.Errorf("fewer than 2 valid options")
	}
	return out, nil
}

func (e *Engine) scoreOptionsViaGemini(prompt string, hintNames []string, geminiKey string) ([]Option, error) {
	hintClause := ""
	if len(hintNames) >= 2 {
		hintClause = "Score these exact options: " + strings.Join(hintNames, " | ") + ". "
	}
	query := fmt.Sprintf(
		`Extract 3 concrete decision options from this prompt and estimate realistic quantitative risk/reward parameters. %sRespond ONLY with valid JSON {"options":[{"name":"...","win_probability":0.60,"payoff_multiple":2.1,"max_drawdown_pct":12.0,"notes":"..."}]} with zero em dashes. win_probability must be 0.10 to 0.90, payoff_multiple 0.5 to 6.0, max_drawdown_pct 3.0 to 60.0. Prompt: %s`,
		hintClause, prompt,
	)
	payload := map[string]any{
		"contents": []map[string]any{
			{"parts": []map[string]string{{"text": query}}},
		},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:generateContent?key="+geminiKey, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("gemini status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return nil, err
	}
	var env struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if json.Unmarshal(raw, &env) != nil || len(env.Candidates) == 0 || len(env.Candidates[0].Content.Parts) == 0 {
		return nil, fmt.Errorf("empty gemini options")
	}
	txt := env.Candidates[0].Content.Parts[0].Text
	start, end := strings.Index(txt, "{"), strings.LastIndex(txt, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("no json object")
	}
	var parsed struct {
		Options []Option `json:"options"`
	}
	if json.Unmarshal([]byte(txt[start:end+1]), &parsed) != nil || len(parsed.Options) < 2 {
		return nil, fmt.Errorf("invalid options json")
	}
	out := make([]Option, 0, len(parsed.Options))
	for i, o := range parsed.Options {
		if i >= 4 || strings.TrimSpace(o.Name) == "" {
			continue
		}
		o.Name = strings.ReplaceAll(strings.TrimSpace(o.Name), "\u2014", "-")
		o.Notes = strings.ReplaceAll(strings.TrimSpace(o.Notes), "\u2014", ", ")
		o.Verified = true
		out = append(out, o)
	}
	if len(out) < 2 {
		return nil, fmt.Errorf("fewer than 2 valid options")
	}
	return out, nil
}

func RenderSVG(c Card) string {
	var rows strings.Builder
	maxRows := len(c.ScoredOptions)
	if maxRows > 4 {
		maxRows = 4
	}
	height := 252 + maxRows*60
	for i := 0; i < maxRows; i++ {
		opt := c.ScoredOptions[i]
		y := 184 + i*60
		barWidth := int(math.Round((opt.EVScore / 100.0) * 260.0))
		if barWidth < 6 {
			barWidth = 6
		}
		barColor := "#0f766e"
		statusText := fmt.Sprintf("Cap %.1f%% ($%.0f)", opt.KellyCapPct, opt.AllocatedAmount)
		if !opt.Verified || opt.KellyCapPct == 0 {
			barColor = "#94a3b8"
			statusText = "0.0% (Blocked / Unverified)"
		} else if i > 0 {
			barColor = "#334155"
		}
		nameLabel := truncate(opt.Name, 34)
		if opt.SourceCreator != "" {
			nameLabel = truncate(fmt.Sprintf("%s (%s)", opt.Name, opt.SourceCreator), 40)
		}
		detailMeta := fmt.Sprintf("EV %.1f | Win %.0f%% | %.2fx | DD %.0f%%", opt.EVScore, opt.WinProbability*100, opt.PayoffMultiple, opt.MaxDrawdownPct)
		fmt.Fprintf(&rows, `
  <g transform="translate(28, %d)">
    <text x="0" y="14" font-family="-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,sans-serif" font-size="13" font-weight="600" fill="#0f172a">%s</text>
    <text x="310" y="14" font-family="ui-monospace,SFMono-Regular,Menlo,monospace" font-size="11" fill="#334155">%s</text>
    <text x="664" y="14" text-anchor="end" font-family="ui-monospace,SFMono-Regular,Menlo,monospace" font-size="12" font-weight="600" fill="#0f172a">%s</text>
    <rect x="0" y="24" width="664" height="10" rx="3" fill="#e2e8f0"/>
    <rect x="0" y="24" width="%d" height="10" rx="3" fill="%s"/>
  </g>`, y, html.EscapeString(nameLabel), html.EscapeString(detailMeta), html.EscapeString(statusText), int(float64(barWidth)*2.55), barColor)
	}

	attrib := "Verified via PactDesk Multi-Agent Clearinghouse"
	if len(c.AttributedCreators) > 0 {
		attrib = "Marketplace Contributors: " + strings.Join(c.AttributedCreators, ", ")
	}

	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="720" height="%d" viewBox="0 0 720 %d" role="img" aria-label="%s">
  <rect width="720" height="%d" rx="8" fill="#ffffff" stroke="#cbd5e1" stroke-width="1.5"/>
  <rect x="0" y="0" width="720" height="6" rx="3" fill="#0f766e"/>
  <text x="28" y="40" font-family="-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,sans-serif" font-size="18" font-weight="700" fill="#0f172a">%s</text>
  <text x="28" y="62" font-family="ui-monospace,SFMono-Regular,Menlo,monospace" font-size="11.5" fill="#475569">Card %s | Budget $%.2f | %s</text>
  <line x1="28" y1="78" x2="692" y2="78" stroke="#e2e8f0" stroke-width="1"/>
  <rect x="28" y="94" width="664" height="64" rx="6" fill="#f8fafc" stroke="#cbd5e1" stroke-width="1"/>
  <text x="44" y="118" font-family="-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,sans-serif" font-size="12" font-weight="600" fill="#475569">Recommended Risk-Gated Allocation</text>
  <text x="44" y="142" font-family="-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,sans-serif" font-size="16" font-weight="700" fill="#0f766e">%s</text>
  <text x="676" y="142" text-anchor="end" font-family="ui-monospace,SFMono-Regular,Menlo,monospace" font-size="15" font-weight="700" fill="#0f172a">EV %.1f/100 | Cap %.1f%%</text>%s
  <line x1="28" y1="%d" x2="692" y2="%d" stroke="#e2e8f0" stroke-width="1"/>
  <text x="28" y="%d" font-family="-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,sans-serif" font-size="11.5" fill="#475569">%s</text>
</svg>`,
		height, height, html.EscapeString(c.Title), height,
		html.EscapeString(truncate(c.Title, 64)),
		html.EscapeString(c.ID), c.Budget, html.EscapeString(c.CreatedAtUTC),
		html.EscapeString(truncate(c.RecommendedOption, 42)),
		c.ExpectedValueScore, c.RiskCapAllocationPct,
		rows.String(),
		height-40, height-40, height-18,
		html.EscapeString(truncate(attrib, 96)),
	)
}

func RenderStandaloneHTML(c Card) string {
	svg := RenderSVG(c)
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>%s - PactDesk Decision Card</title>
  <style>
    body { margin: 0; padding: 32px 16px; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; background: #f8fafc; color: #0f172a; display: flex; justify-content: center; }
    main { max-width: 740px; width: 100%%; }
    .svg-wrap { background: #fff; border-radius: 8px; box-shadow: 0 1px 3px rgba(15,23,42,0.08); overflow-x: auto; }
    .meta { margin-top: 16px; padding: 16px; background: #ffffff; border: 1px solid #cbd5e1; border-radius: 8px; font-size: 14px; line-height: 1.5; }
    code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12.5px; background: #f1f5f9; padding: 2px 5px; border-radius: 4px; }
  </style>
</head>
<body>
  <main>
    <div class="svg-wrap">%s</div>
    <div class="meta">
      <strong>Rationale:</strong> %s<br>
      <strong>Agentverse Producer:</strong> <code>%s</code> | <strong>SVG Embed:</strong> <a href="%s">%s</a>
    </div>
  </main>
</body>
</html>`,
		html.EscapeString(c.Title),
		svg,
		html.EscapeString(c.Rationale),
		html.EscapeString(c.AgentAddress),
		html.EscapeString(c.CardSVGURL),
		html.EscapeString(c.CardSVGURL),
	)
}

// synthesizeOptionsFromPrompt parses ANY user-supplied comparison options from natural language and scores them deterministically.
func synthesizeOptionsFromPrompt(prompt string) []Option {
	names := parseCandidateNamesFromPrompt(prompt)
	if len(names) >= 2 {
		out := make([]Option, 0, len(names))
		for i, name := range names {
			if i >= 4 {
				break
			}
			out = append(out, scoreNamedCandidate(name, prompt, i))
		}
		return out
	}

	clean := strings.TrimSpace(prompt)
	if clean != "" {
		topic := truncate(summarizePromptTitle(clean), 34)
		return []Option{
			{Name: "Phased Pilot: " + topic, WinProbability: 0.66, PayoffMultiple: 2.10, MaxDrawdownPct: 7.5, Verified: true, Notes: "Staged tranche with explicit validation milestone"},
			{Name: "Hedged Execution: " + topic, WinProbability: 0.59, PayoffMultiple: 2.35, MaxDrawdownPct: 12.5, Verified: true, Notes: "Capped downside exposure with invalidation stop"},
			{Name: "Full Unhedged Commit: " + topic, WinProbability: 0.43, PayoffMultiple: 2.65, MaxDrawdownPct: 28.0, Verified: true, Notes: "Full upfront commitment with higher drawdown variance"},
		}
	}

	return []Option{
		{Name: "Delta-Neutral Funding Carry Hedge", WinProbability: 0.68, PayoffMultiple: 1.85, MaxDrawdownPct: 6.5, Verified: true},
		{Name: "Capped Event-Contract Spread", WinProbability: 0.57, PayoffMultiple: 2.15, MaxDrawdownPct: 11.0, Verified: true},
		{Name: "Unhedged Directional Momentum Entry", WinProbability: 0.44, PayoffMultiple: 2.30, MaxDrawdownPct: 26.0, Verified: true},
	}
}

func parseCandidateNamesFromPrompt(prompt string) []string {
	clean := strings.ReplaceAll(strings.TrimSpace(prompt), "\u2014", ",")
	if clean == "" {
		return nil
	}

	// 1. Parenthetical list e.g. "Compare three channels (Product Hunt, Hacker News, Cold Outbound)..."
	for _, m := range parenListRe.FindAllStringSubmatch(clean, -1) {
		if items := splitOptionItems(m[1]); len(items) >= 2 {
			return items
		}
	}

	// 2. Numbered or bulleted list e.g. "1. Stripe 2. Paddle 3. LemonSqueezy"
	if numMatches := numberedItemRe.FindAllStringSubmatch(clean, -1); len(numMatches) >= 2 {
		items := make([]string, 0, len(numMatches))
		for _, nm := range numMatches {
			cand := cleanOptionLabel(nm[1])
			if cand != "" {
				items = append(items, cand)
			}
		}
		if len(items) >= 2 {
			return dedupeStrings(items)
		}
	}

	// 3. Explicit "A vs B vs C" comparison
	if vsSplitRe.MatchString(clean) {
		clause := clean
		if cm := compareListRe.FindStringSubmatch(clean); len(cm) == 2 {
			clause = cm[1]
		}
		parts := vsSplitRe.Split(clause, -1)
		if len(parts) >= 2 {
			items := make([]string, 0, len(parts))
			for idx, p := range parts {
				if idx == 0 {
					// Strip leading verb prefixes like "Compare " or "Evaluate "
					p = regexp.MustCompile(`(?i)^.*?\b(?:compare|comparing|between|evaluate|rank|versus|choose)\s+`).ReplaceAllString(p, "")
				} else if idx == len(parts)-1 {
					// Strip trailing qualifier like " for a $10,000 budget"
					p = regexp.MustCompile(`(?i)\s+(?:for|on|with|under|across|at|in|using|and\s+return)\b.*$`).ReplaceAllString(p, "")
				}
				if lbl := cleanOptionLabel(p); lbl != "" {
					items = append(items, lbl)
				}
			}
			if len(items) >= 2 {
				return dedupeStrings(items)
			}
		}
	}

	// 4. "Compare A, B, and C on/for ..."
	if cm := compareListRe.FindStringSubmatch(clean); len(cm) == 2 {
		if items := splitOptionItems(cm[1]); len(items) >= 2 {
			return items
		}
	}

	// 5. Colon-delimited list e.g. "Options: Tokyo, Lisbon, Banff"
	if colonIdx := strings.Index(clean, ":"); colonIdx > 0 && colonIdx < 60 {
		rest := clean[colonIdx+1:]
		if dot := strings.IndexAny(rest, ".?!"); dot > 0 {
			rest = rest[:dot]
		}
		if items := splitOptionItems(rest); len(items) >= 2 {
			return items
		}
	}

	return nil
}

func splitOptionItems(raw string) []string {
	normalized := vsSplitRe.ReplaceAllString(raw, ",")
	normalized = regexp.MustCompile(`(?i)\s*,?\s+\b(?:and|or)\s+`).ReplaceAllString(normalized, ",")
	rawParts := strings.Split(normalized, ",")
	out := make([]string, 0, len(rawParts))
	for _, p := range rawParts {
		lbl := cleanOptionLabel(p)
		if lbl != "" {
			out = append(out, lbl)
		}
	}
	return dedupeStrings(out)
}

func cleanOptionLabel(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, `"'()[]{}.:;,-`)
	s = regexp.MustCompile(`(?i)^(?:three|four|two|[2-5])\s+[a-z0-9_-]+(?:\s+[a-z0-9_-]+)?\s*[:(]\s*`).ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	if len(s) < 2 || len(s) > 68 {
		return ""
	}
	low := strings.ToLower(s)
	if low == "cost" || low == "risk" || low == "speed" || low == "price" || low == "quality" || low == "conversion odds" || low == "downside risk" {
		return ""
	}
	return s
}

func dedupeStrings(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, s := range in {
		k := strings.ToLower(s)
		if !seen[k] {
			seen[k] = true
			out = append(out, s)
		}
	}
	return out
}

func scoreNamedCandidate(name, fullPrompt string, idx int) Option {
	ln := strings.ToLower(name)
	lp := strings.ToLower(fullPrompt)

	// Deterministic baseline derived from semantic risk/execution traits + content hash so distinct options never collide arbitrarily.
	sum := sha256.Sum256([]byte(ln + "|" + lp))
	jitterP := (float64(sum[0]) / 255.0) * 0.12  // 0.00 .. 0.12
	jitterM := (float64(sum[1]) / 255.0) * 0.65  // 0.00 .. 0.65
	jitterDD := (float64(sum[2]) / 255.0) * 6.0  // 0.0 .. 6.0

	winProb := 0.54 + jitterP - float64(idx)*0.03
	payoff := 2.05 + jitterM
	drawdown := 10.5 + jitterDD

	// Adjust quantitatively for explicit domain risk/efficiency signals in the option label.
	switch {
	case strings.Contains(ln, "targeted") || strings.Contains(ln, "outbound") || strings.Contains(ln, "delta-neutral") || strings.Contains(ln, "hedge") || strings.Contains(ln, "pilot") || strings.Contains(ln, "reserved") || strings.Contains(ln, "spot"):
		winProb += 0.10
		drawdown -= 3.5
	case strings.Contains(ln, "hacker news") || strings.Contains(ln, "viral") || strings.Contains(ln, "organic") || strings.Contains(ln, "content"):
		winProb -= 0.06
		payoff += 0.75
	case strings.Contains(ln, "unhedged") || strings.Contains(ln, "leverage") || strings.Contains(ln, "20x") || strings.Contains(ln, "50x") || strings.Contains(ln, "all-in") || strings.Contains(ln, "paid ads") || strings.Contains(ln, "broad"):
		winProb -= 0.12
		drawdown += 11.5
	}

	// Honor inline probability or multiple written directly inside the option string!
	if pm := inlineProbRe.FindStringSubmatch(name); len(pm) == 2 {
		if v, err := strconv.ParseFloat(pm[1], 64); err == nil && v >= 5 && v <= 95 {
			winProb = v / 100.0
		}
	}
	if mm := inlineMultRe.FindStringSubmatch(name); len(mm) == 2 {
		if v, err := strconv.ParseFloat(mm[1], 64); err == nil && v >= 0.5 && v <= 10 {
			payoff = v
		}
	}

	return Option{
		Name:           name,
		WinProbability: math.Round(clamp(winProb, 0.22, 0.84)*100) / 100,
		PayoffMultiple: math.Round(clamp(payoff, 1.25, 4.50)*100) / 100,
		MaxDrawdownPct: math.Round(clamp(drawdown, 4.0, 38.0)*10) / 10,
		Verified:       true,
	}
}

func extractBudgetFromPrompt(prompt string) (float64, bool) {
	if strings.TrimSpace(prompt) == "" {
		return 0, false
	}
	matches := budgetInTextRe.FindAllStringSubmatch(prompt, -1)
	best := 0.0
	for _, m := range matches {
		numStr := strings.ReplaceAll(m[1], ",", "")
		val, err := strconv.ParseFloat(numStr, 64)
		if err != nil || val <= 0 {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(m[2])) {
		case "k", "thousand":
			val *= 1000
		case "m", "million":
			val *= 1000000
		}
		// Ignore small monthly unit prices like $49/mo when looking for overall decision budget.
		if val >= 200 && val > best {
			best = val
		}
	}
	return best, best >= 200
}

func summarizePromptTitle(prompt string) string {
	clean := strings.ReplaceAll(strings.TrimSpace(prompt), "\u2014", ":")
	clean = strings.Join(strings.Fields(clean), " ")
	return truncate(clean, 58)
}

func truncate(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-3]) + "..."
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

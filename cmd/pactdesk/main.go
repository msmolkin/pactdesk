package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pactdesk/pactdesk/internal/adapters"
	"github.com/pactdesk/pactdesk/internal/dealcard"
	"github.com/pactdesk/pactdesk/internal/factpulse"
	"github.com/pactdesk/pactdesk/internal/guard"
	"github.com/pactdesk/pactdesk/internal/oddsguard"
	"github.com/pactdesk/pactdesk/internal/shieldgate"
	"github.com/pactdesk/pactdesk/internal/web"
)

type AgentDirectory struct {
	FactPulse  string `json:"factpulse"`
	ShieldGate string `json:"shieldgate"`
	DealCard   string `json:"dealcard"`
	PactBroker string `json:"pactbroker"`
}

type Server struct {
	maxInputChars      int
	sphereURL          string
	activeIntegrations []string
	limiter            *guard.Limiter
	shield             *shieldgate.Engine
	verifier           *factpulse.Verifier
	cards              *dealcard.Engine
	odds               *oddsguard.Scanner
	broker             *adapters.Broker
	indexTmpl          *template.Template
	iconSVG            []byte

	addrMu sync.RWMutex
	addrs  AgentDirectory
}

type ServerConfig struct {
	ListenAddr            string
	PublicBaseURL         string
	UAgentBridgeURL       string
	SphereURL             string
	DataDir               string
	MaxInputChars         int
	RateLimitPerMin       int
	DailyLLMCallCap       int64
	BoughtConfigPath      string
	TeamConfigPath        string
	ASI1Key               string
	PerplexityKey         string
	GeminiKey             string
	GlasserKey            string
	AIsaKey               string
	RunwareKey            string
	SigningSeed           string
	EnableLive1024Scanner bool
	EnableLiveVerifiers   bool
	IconPath              string
}

func NewServer(cfg ServerConfig) (*Server, error) {
	if cfg.MaxInputChars <= 0 {
		cfg.MaxInputChars = 1500
	}
	if cfg.PublicBaseURL == "" {
		if strings.HasPrefix(cfg.ListenAddr, ":") {
			cfg.PublicBaseURL = "http://127.0.0.1" + cfg.ListenAddr
		} else {
			cfg.PublicBaseURL = "http://" + cfg.ListenAddr
		}
	}

	addrs := AgentDirectory{
		FactPulse:  envOrDefault("FACTPULSE_AGENT_ADDR", "agent1qgs7sjj83qkddfgw5c4qy4crkrnrspt74jxwpl29qjduq85faqnsq5nvfc9"),
		ShieldGate: envOrDefault("SHIELDGATE_AGENT_ADDR", "agent1qtjsnpn4f9s8zs6n862scrkw0mn7yrg87m4j6p9qqy35ju8zgnakjqksv9s"),
		DealCard:   envOrDefault("DEALCARD_AGENT_ADDR", "agent1qfpckqp7pmnkpfvmg2ry438w8wjt7auppgytwzxt2d8fqpd70qepzfau0fa"),
		PactBroker: envOrDefault("PACTBROKER_AGENT_ADDR", "agent1qdyp670jnf0qhx6ydygmamx4w2wgvv2hxctrjlx92cj4khd32qdgyle7yza"),
	}

	limiter := guard.NewLimiter(cfg.RateLimitPerMin, cfg.DailyLLMCallCap)
	shield := shieldgate.NewEngine(cfg.SigningSeed, addrs.ShieldGate)
	verifier := factpulse.NewVerifier(cfg.PerplexityKey, cfg.GeminiKey, addrs.FactPulse, limiter)
	verifier.SetASI1Key(cfg.ASI1Key)
	verifier.SetAIsaKey(cfg.AIsaKey)
	verifier.SetGlasserKey(cfg.GlasserKey)
	verifier.SetEnableLivePublicData(cfg.EnableLiveVerifiers)

	cards := dealcard.NewEngine(cfg.PublicBaseURL, addrs.DealCard)
	if strings.TrimSpace(cfg.DataDir) != "" {
		cards.SetStorageDir(filepath.Join(cfg.DataDir, "cards"))
	}
	cards.SetModelAssessor(cfg.GeminiKey, limiter)
	cards.SetASI1AndRunwareKeys(cfg.ASI1Key, cfg.RunwareKey)

	odds := oddsguard.NewScanner(cfg.EnableLive1024Scanner)
	localURL := "http://" + normalizeLoopback(cfg.ListenAddr)
	broker := adapters.NewBroker(cfg.BoughtConfigPath, localURL, addrs.PactBroker, shield, verifier, cards)
	if strings.TrimSpace(cfg.UAgentBridgeURL) != "" {
		broker.SetUAgentBridgeURL(cfg.UAgentBridgeURL)
	}
	if strings.TrimSpace(cfg.TeamConfigPath) != "" {
		broker.SetTeamConfigPath(cfg.TeamConfigPath)
	}

	sphereURL := strings.TrimSpace(cfg.SphereURL)
	if sphereURL == "" {
		sphereURL = "https://asi1.ai/invite?channelInviteKey=bFLrEgU6eE7KWWXhW0MC7BiiRJ22U0yIOTM0YdenqC8"
	}

	integrations := []string{"fetch_uagents", "asi_one_chat_protocol", "band_shared_governance", "finch_skill_suite"}
	if cfg.EnableLive1024Scanner {
		integrations = append(integrations, "1024ex_public_feeds")
	}
	if strings.TrimSpace(cfg.ASI1Key) != "" {
		integrations = append(integrations, "asi1_mini_llm")
	}
	if strings.TrimSpace(cfg.GlasserKey) != "" {
		integrations = append(integrations, "glasser_data_api")
	}
	if strings.TrimSpace(cfg.RunwareKey) != "" {
		integrations = append(integrations, "runware_visual_inference")
	}
	if strings.TrimSpace(cfg.AIsaKey) != "" {
		integrations = append(integrations, "aisa_unified_gateway")
	}

	tmpl, err := template.ParseFS(web.Assets, "templates/index.html")
	if err != nil {
		return nil, err
	}

	iconBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" rx="12" fill="#0f766e"/><path d="M18 33l10 10 18-22" stroke="#ffffff" stroke-width="6" fill="none" stroke-linecap="round" stroke-linejoin="round"/></svg>`)
	if cfg.IconPath != "" {
		if b, err := os.ReadFile(cfg.IconPath); err == nil && len(b) > 0 {
			iconBytes = b
		}
	}

	return &Server{
		maxInputChars:      cfg.MaxInputChars,
		sphereURL:          sphereURL,
		activeIntegrations: integrations,
		limiter:            limiter,
		shield:             shield,
		verifier:           verifier,
		cards:              cards,
		odds:               odds,
		broker:             broker,
		indexTmpl:          tmpl,
		iconSVG:            iconBytes,
		addrs:              addrs,
	}, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	staticSub, _ := fs.Sub(web.Assets, "static")
	fileServer := http.FileServer(http.FS(staticSub))
	mux.HandleFunc("GET /static/icon.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		_, _ = w.Write(s.iconSVG)
	})
	mux.Handle("GET /static/", http.StripPrefix("/static/", fileServer))

	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /api/v1/agents", s.handleGetAgents)
	mux.HandleFunc("POST /api/v1/internal/register-addresses", s.handleRegisterAddresses)

	mux.HandleFunc("POST /api/v1/factpulse", s.withPublicGuards(s.handleFactPulse))
	mux.HandleFunc("POST /api/v1/shieldgate", s.withPublicGuards(s.handleShieldGate))
	mux.HandleFunc("POST /api/v1/dealcard", s.withPublicGuards(s.handleDealCard))
	mux.HandleFunc("POST /api/v1/dealcard/{id}/visual", s.withPublicGuards(s.handleDealCardVisual))
	mux.HandleFunc("GET /api/v1/oddsguard", s.withPublicGuards(s.handleOddsGuard))
	mux.HandleFunc("POST /api/v1/clearinghouse/run", s.withPublicGuards(s.handleClearinghouseRun))
	mux.HandleFunc("GET /api/v1/a2a/runs", s.withPublicGuards(s.handleListA2ARuns))
	mux.HandleFunc("GET /api/v1/a2a/runs/{id}", s.withPublicGuards(s.handleGetA2ARun))
	mux.HandleFunc("POST /api/v1/a2a/runs/{id}/governance", s.withPublicGuards(s.handleRecordGovernance))

	// Built-in staging specialist HTTP endpoints used before Friday 2:00 PM Market Rush purchases.
	mux.HandleFunc("POST /api/v1/demo-specialists/regime", s.handleStagingRegimeSpecialist)
	mux.HandleFunc("POST /api/v1/demo-specialists/diligence", s.handleStagingDiligenceSpecialist)

	mux.HandleFunc("GET /cards/{id}", s.handleCardView)
	mux.HandleFunc("GET /{$}", s.handleIndex)

	return mux
}

func (s *Server) withPublicGuards(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if err := s.limiter.AllowIP(guard.ClientIP(r)); err != nil {
			writeJSONError(w, http.StatusTooManyRequests, err.Error())
			return
		}
		next(w, r)
	}
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	s.addrMu.RLock()
	addrs := s.addrs
	s.addrMu.RUnlock()

	data := struct {
		BoughtCreations []adapters.BoughtCreation
		TeamMembers     []adapters.TeamMember
		SphereURL       string
		FactPulseAddr   string
		ShieldGateAddr  string
		DealCardAddr    string
		BrokerAddr      string
	}{
		BoughtCreations: s.broker.Creations(),
		TeamMembers:     s.broker.TeamMembers(),
		SphereURL:       s.sphereURL,
		FactPulseAddr:   addrs.FactPulse,
		ShieldGateAddr:  addrs.ShieldGate,
		DealCardAddr:    addrs.DealCard,
		BrokerAddr:      addrs.PactBroker,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = s.indexTmpl.Execute(w, data)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.addrMu.RLock()
	addrs := s.addrs
	s.addrMu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":              "ok",
		"service":             "pactdesk",
		"agents":              addrs,
		"team_members":        len(s.broker.TeamMembers()),
		"bought_integrations": len(s.broker.Creations()),
		"active_integrations": s.activeIntegrations,
		"asi1_sphere_url":     s.sphereURL,
		"upstream_calls_used": s.limiter.UpstreamUsed(),
		"timestamp_utc":       time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleGetAgents(w http.ResponseWriter, r *http.Request) {
	s.addrMu.RLock()
	addrs := s.addrs
	s.addrMu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"own_agents":          addrs,
		"team_members":        s.broker.TeamMembers(),
		"bought_creations":    s.broker.Creations(),
		"active_integrations": s.activeIntegrations,
		"asi1_sphere_url":     s.sphereURL,
	})
}

func (s *Server) handleRegisterAddresses(w http.ResponseWriter, r *http.Request) {
	ip := guard.ClientIP(r)
	if ip != "127.0.0.1" && ip != "::1" && !strings.HasPrefix(ip, "127.") {
		writeJSONError(w, http.StatusForbidden, "loopback sidecar access only")
		return
	}
	var incoming AgentDirectory
	if err := decodeJSON(r, &incoming); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.addrMu.Lock()
	if incoming.FactPulse != "" {
		s.addrs.FactPulse = incoming.FactPulse
		s.verifier.SetAgentAddress(incoming.FactPulse)
	}
	if incoming.ShieldGate != "" {
		s.addrs.ShieldGate = incoming.ShieldGate
		s.shield.SetAgentAddress(incoming.ShieldGate)
	}
	if incoming.DealCard != "" {
		s.addrs.DealCard = incoming.DealCard
		s.cards.SetAgentAddress(incoming.DealCard)
	}
	if incoming.PactBroker != "" {
		s.addrs.PactBroker = incoming.PactBroker
		s.broker.SetBrokerAddress(incoming.PactBroker)
	}
	cur := s.addrs
	s.addrMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"updated": true, "agents": cur})
}

func (s *Server) handleFactPulse(w http.ResponseWriter, r *http.Request) {
	var req factpulse.Request
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	clean, err := guard.ValidateInput(req.Claim, s.maxInputChars)
	if err != nil || clean == "" {
		writeJSONError(w, http.StatusBadRequest, "claim is required and must be <= 1500 characters")
		return
	}
	req.Claim = clean
	req.Context, _ = guard.ValidateInput(req.Context, s.maxInputChars)
	writeJSON(w, http.StatusOK, s.verifier.Verify(r.Context(), req))
}

func (s *Server) handleShieldGate(w http.ResponseWriter, r *http.Request) {
	var req shieldgate.Request
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	clean, err := guard.ValidateInput(req.RawText, s.maxInputChars)
	if err != nil || clean == "" {
		writeJSONError(w, http.StatusBadRequest, "raw_text is required and must be <= 1500 characters")
		return
	}
	req.RawText = clean
	writeJSON(w, http.StatusOK, s.shield.Inspect(req))
}

func (s *Server) handleDealCard(w http.ResponseWriter, r *http.Request) {
	var req dealcard.Request
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	var err error
	if req.Prompt, err = guard.ValidateInput(req.Prompt, s.maxInputChars); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Title, err = guard.ValidateInput(req.Title, 160); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.cards.Build(req))
}

func (s *Server) handleOddsGuard(w http.ResponseWriter, r *http.Request) {
	q, err := guard.ValidateInput(r.URL.Query().Get("query"), 120)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.odds.Scan(r.Context(), q))
}

func (s *Server) handleClearinghouseRun(w http.ResponseWriter, r *http.Request) {
	var req adapters.RunRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	clean, err := guard.ValidateInput(req.TaskPrompt, s.maxInputChars)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.TaskPrompt = clean
	writeJSON(w, http.StatusOK, s.broker.Execute(r.Context(), req))
}

func (s *Server) handleListA2ARuns(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"runs": s.broker.RecentRuns(10),
	})
}

func (s *Server) handleGetA2ARun(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	run, ok := s.broker.GetRun(id)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "run_id not found in clearinghouse ledger")
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleRecordGovernance(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var act adapters.GovernanceActionRequest
	if err := decodeJSON(r, &act); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	act.Actor, _ = guard.ValidateInput(act.Actor, 80)
	act.Decision, _ = guard.ValidateInput(act.Decision, 64)
	act.Notes, _ = guard.ValidateInput(act.Notes, 280)
	updated, err := s.broker.RecordGovernanceDecision(id, act)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDealCardVisual(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSuffix(strings.TrimSpace(r.PathValue("id")), ".svg")
	updated, err := s.cards.GenerateRunwareVisual(id)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleCardView(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(r.PathValue("id"))
	wantSVG := strings.HasSuffix(rawID, ".svg")
	cardID := strings.TrimSuffix(rawID, ".svg")
	card, ok := s.cards.Get(cardID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if wantSVG {
		w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=300")
		_, _ = w.Write([]byte(dealcard.RenderSVG(card)))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(dealcard.RenderStandaloneHTML(card)))
}

func (s *Server) handleStagingRegimeSpecialist(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Prompt string `json:"prompt"`
	}
	_ = decodeJSON(r, &body)
	lp := strings.ToLower(body.Prompt)

	if strings.Contains(lp, "vendor") || strings.Contains(lp, "outbound") || strings.Contains(lp, "saas") || strings.Contains(lp, "b2b") {
		writeJSON(w, http.StatusOK, map[string]any{
			"reply": `{"action":"APPROVE","asset":"FOUNDER_OUTBOUND","max_risk_pct":1.8,"confidence":0.86,"summary":"Fetch.ai uAgents A2A procurement check: direct technical founder outbound converts 2.4x higher than broad launch blasts with capped CAC payback under 60 days."}`,
		})
		return
	}

	query := "crypto"
	if strings.Contains(lp, "sol") {
		query = "sol"
	} else if strings.Contains(lp, "nvda") || strings.Contains(lp, "compute") || strings.Contains(lp, "equit") {
		query = "equities"
	}
	report := s.odds.Scan(r.Context(), query)
	if len(report.Opportunities) > 0 {
		top := report.Opportunities[0]
		summary := fmt.Sprintf(
			"Fetch.ai Agentverse specialist scan (%s): %s 8h funding sits at %.2f bps (%.2f%% annualized, mark $%.2f vs ref $%.2f); recommended stance %s.",
			report.DataSource, top.Symbol, top.FundingRate8hBps, top.AnnualizedCarryPct, top.MarkPriceUSD, top.ReferenceSpotUSD, top.RecommendedStance,
		)
		payload, _ := json.Marshal(map[string]any{
			"action":       "HEDGE",
			"asset":        top.Symbol,
			"max_risk_pct": top.MaxEquityRiskCapPct,
			"confidence":   0.88,
			"summary":      summary,
		})
		writeJSON(w, http.StatusOK, map[string]any{"reply": string(payload)})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"reply": `{"action":"HEDGE","asset":"BTC-USDC","max_risk_pct":2.0,"confidence":0.87,"summary":"Fetch.ai uAgents market specialist: 8h perpetual funding spread supports delta-neutral basis capture without directional liquidation exposure."}`,
	})
}

func (s *Server) handleStagingDiligenceSpecialist(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Prompt string `json:"prompt"`
	}
	_ = decodeJSON(r, &body)
	lp := strings.ToLower(body.Prompt)

	if strings.Contains(lp, "vendor") || strings.Contains(lp, "outbound") || strings.Contains(lp, "saas") || strings.Contains(lp, "b2b") {
		writeJSON(w, http.StatusOK, map[string]any{
			"reply": `{"action":"VERIFY","asset":"HN_SHOW_LAUNCH","max_risk_pct":1.2,"confidence":0.82,"summary":"Agentverse diligence check: pair developer-led technical launch artifacts with SLA-capped contract milestones before releasing vendor retainers."}`,
		})
		return
	}
	if strings.Contains(lp, "compute") || strings.Contains(lp, "cloud") || strings.Contains(lp, "supplier") {
		writeJSON(w, http.StatusOK, map[string]any{
			"reply": `{"action":"APPROVE","asset":"NVDA-USDC","max_risk_pct":1.5,"confidence":0.85,"summary":"Agentverse supplier diligence: cloud GPU spot-to-reserved spread favors staged 30-day capacity reservations capped at 1.5% tranche risk."}`,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"reply": `{"action":"APPROVE","asset":"SOL-USDC","max_risk_pct":1.5,"confidence":0.84,"summary":"Agentverse liquidity diligence: cross-exchange orderbook depth and public catalyst schedule support a 1.5% risk-capped tranche with hard stop invalidation."}`,
	})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64*1024))
	if err := dec.Decode(dst); err != nil {
		return errors.New("invalid JSON request body")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

func writeJSONError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

func envOrDefault(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envIntOrDefault(k string, def int) int {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func loadSecretWithHomeFallback(directEnv, fileEnv, defaultSecretFilename string) string {
	if val := guard.LoadSecret(directEnv, fileEnv); val != "" {
		return val
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		p := filepath.Join(home, ".secrets", defaultSecretFilename)
		if b, err := os.ReadFile(p); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

func normalizeLoopback(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "127.0.0.1:8088"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

func main() {
	listenAddr := envOrDefault("PACTDESK_LISTEN_ADDR", "127.0.0.1:8088")
	uagentPort := envIntOrDefault("UAGENTS_BASE_PORT", 8101)
	cfg := ServerConfig{
		ListenAddr:            listenAddr,
		PublicBaseURL:         envOrDefault("PACTDESK_PUBLIC_BASE_URL", "http://"+normalizeLoopback(listenAddr)),
		UAgentBridgeURL:       envOrDefault("UAGENTS_BRIDGE_INTERNAL_URL", fmt.Sprintf("http://127.0.0.1:%d/internal/a2a/chat", uagentPort)),
		SphereURL:             envOrDefault("ASI1_SPHERE_URL", "https://asi1.ai/invite?channelInviteKey=bFLrEgU6eE7KWWXhW0MC7BiiRJ22U0yIOTM0YdenqC8"),
		DataDir:               envOrDefault("PACTDESK_DATA_DIR", "data"),
		MaxInputChars:         envIntOrDefault("PUBLIC_MAX_INPUT_CHARS", 1500),
		RateLimitPerMin:       envIntOrDefault("PUBLIC_RATE_LIMIT_PER_MIN", 60),
		DailyLLMCallCap:       int64(envIntOrDefault("PUBLIC_DAILY_LLM_CALL_CAP", 600)),
		BoughtConfigPath:      envOrDefault("BOUGHT_CREATIONS_FILE", filepath.Join("adapters", "bought_creations.yaml")),
		TeamConfigPath:        envOrDefault("TEAM_ROSTER_FILE", filepath.Join("adapters", "team_roster.yaml")),
		ASI1Key:               loadSecretWithHomeFallback("ASI1_API_KEY", "ASI1_API_KEY_FILE", "winterhack_asi1_key"),
		PerplexityKey:         loadSecretWithHomeFallback("PERPLEXITY_API_KEY", "PERPLEXITY_API_KEY_FILE", "winterhack_perplexity_key"),
		GeminiKey:             loadSecretWithHomeFallback("GEMINI_API_KEY", "GEMINI_API_KEY_FILE", "winterhack_gemini_key"),
		GlasserKey:            loadSecretWithHomeFallback("GLASSER_API_KEY", "GLASSER_API_KEY_FILE", "winterhack_glasser_key"),
		AIsaKey:               loadSecretWithHomeFallback("AISA_API_KEY", "AISA_API_KEY_FILE", "winterhack_aisa_key"),
		RunwareKey:            loadSecretWithHomeFallback("RUNWARE_API_KEY", "RUNWARE_API_KEY_FILE", "winterhack_runware_key"),
		SigningSeed:           loadSecretWithHomeFallback("PACTDESK_SIGNING_SEED", "PACTDESK_SIGNING_SEED_FILE", "winterhack_signing_seed"),
		EnableLive1024Scanner: strings.EqualFold(envOrDefault("ENABLE_1024EX_PUBLIC_SCANNER", "true"), "true"),
		EnableLiveVerifiers:   strings.EqualFold(envOrDefault("ENABLE_LIVE_PUBLIC_VERIFIERS", "true"), "true"),
		IconPath:              filepath.Join("assets", "icon.svg"),
	}

	srv, err := NewServer(cfg)
	if err != nil {
		log.Fatalf("failed to initialize pactdesk server: %v", err)
	}

	httpServer := &http.Server{
		Addr:              listenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      45 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	log.Printf("PactDesk listening on %s (public base %s)", listenAddr, cfg.PublicBaseURL)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("http server error: %v", err)
	}
}

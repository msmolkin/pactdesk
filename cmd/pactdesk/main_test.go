package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pactdesk/pactdesk/internal/adapters"
)

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	srv, err := NewServer(ServerConfig{
		ListenAddr:            "127.0.0.1:0",
		PublicBaseURL:         "https://pactdesk.example.com",
		DataDir:               t.TempDir(),
		MaxInputChars:         1500,
		RateLimitPerMin:       120,
		DailyLLMCallCap:       10,
		BoughtConfigPath:      filepath.Join("..", "..", "adapters", "bought_creations.yaml"),
		TeamConfigPath:        filepath.Join("..", "..", "adapters", "team_roster.yaml"),
		SigningSeed:           "e2e-test-signing-seed",
		EnableLive1024Scanner: false,
		EnableLiveVerifiers:   false,
	})
	if err != nil {
		t.Fatalf("NewServer error: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	srv.broker.SetLocalBaseURL(ts.URL)
	srv.cards.SetPublicBase(ts.URL)
	return srv, ts
}

func TestEndToEndClearinghouseAndFaultQuarantine(t *testing.T) {
	_, ts := newTestServer(t)

	// 1. Index UI renders with Creator Attribution and zero em dashes.
	idxResp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET / failed: %v", err)
	}
	idxBody, _ := io.ReadAll(idxResp.Body)
	idxResp.Body.Close()
	if idxResp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status=%d", idxResp.StatusCode)
	}
	htmlStr := string(idxBody)
	if !strings.Contains(htmlStr, "Marketplace Integrations") || !strings.Contains(htmlStr, "@clai74") || !strings.Contains(htmlStr, "@rb_robbie99") || !strings.Contains(htmlStr, "@cs61alab") {
		t.Fatalf("expected Marketplace Creator Attribution for @clai74, @rb_robbie99, and @cs61alab in index HTML")
	}
	if strings.Contains(htmlStr, "\u2014") {
		t.Fatalf("found forbidden em dash in index HTML")
	}

	// 2. Execute clearinghouse WITH adversarial fault injection enabled.
	reqBody, _ := json.Marshal(adapters.RunRequest{
		TaskPrompt:             "Evaluate basis carry and catalyst signals and cap downside risk.",
		Budget:                 20000,
		InjectCompromisedAgent: true,
	})
	runResp, err := http.Post(ts.URL+"/api/v1/clearinghouse/run", "application/json", bytes.NewReader(reqBody))
	if err != nil {
		t.Fatalf("POST /api/v1/clearinghouse/run failed: %v", err)
	}
	defer runResp.Body.Close()
	if runResp.StatusCode != http.StatusOK {
		t.Fatalf("clearinghouse status=%d", runResp.StatusCode)
	}
	var run adapters.ClearinghouseRun
	if err := json.NewDecoder(runResp.Body).Decode(&run); err != nil {
		t.Fatalf("decode run: %v", err)
	}

	if len(run.NodeTraces) != 4 {
		t.Fatalf("expected 4 node traces (3 bought + 1 fault probe), got %d", len(run.NodeTraces))
	}
	if run.QuarantinedCount != 1 {
		t.Fatalf("expected 1 quarantined leg, got %d", run.QuarantinedCount)
	}
	if run.TotalCreditsEscrowed != 25 || run.TotalCreditsSettled != 13 {
		t.Fatalf("expected escrowed=25 settled=13 (12 withheld on rogue leg), got escrowed=%d settled=%d",
			run.TotalCreditsEscrowed, run.TotalCreditsSettled)
	}
	if !run.SignatureValid {
		t.Fatalf("expected valid Ed25519 receipt signature")
	}
	if len(run.A2AProtocolTrace) < 7 {
		t.Fatalf("expected multi-peer A2A governance trace entries, got %d", len(run.A2AProtocolTrace))
	}

	// 2b. Verify A2A governance run ledger endpoint returns the recorded trace.
	ledgerResp, err := http.Get(ts.URL + "/api/v1/a2a/runs/" + run.RunID)
	if err != nil {
		t.Fatalf("GET /api/v1/a2a/runs/{id} failed: %v", err)
	}
	ledgerResp.Body.Close()
	if ledgerResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on A2A ledger lookup, got %d", ledgerResp.StatusCode)
	}

	// 2c. Verify BAND human-in-the-loop governance decision appends hop and re-signs Ed25519 receipt.
	govBody, _ := json.Marshal(adapters.GovernanceActionRequest{
		Actor:    "team_lead",
		Decision: "CONFIRM_QUARANTINE_VETO",
		Notes:    "Confirmed quarantine on adversarial 50x leg",
	})
	govResp, err := http.Post(ts.URL+"/api/v1/a2a/runs/"+run.RunID+"/governance", "application/json", bytes.NewReader(govBody))
	if err != nil {
		t.Fatalf("POST governance failed: %v", err)
	}
	var govRun adapters.ClearinghouseRun
	if err := json.NewDecoder(govResp.Body).Decode(&govRun); err != nil {
		t.Fatalf("decode govRun: %v", err)
	}
	govResp.Body.Close()
	if !govRun.SignatureValid || len(govRun.A2AProtocolTrace) != len(run.A2AProtocolTrace)+1 {
		t.Fatalf("expected valid re-signed receipt and +1 governance hop, got valid=%v hops=%d", govRun.SignatureValid, len(govRun.A2AProtocolTrace))
	}

	// 3. Verify generated SVG decision card loads cleanly.
	svgResp, err := http.Get(ts.URL + "/cards/" + run.DecisionCard.ID + ".svg")
	if err != nil {
		t.Fatalf("GET card SVG failed: %v", err)
	}
	svgBytes, _ := io.ReadAll(svgResp.Body)
	svgResp.Body.Close()
	if svgResp.StatusCode != http.StatusOK || !strings.Contains(string(svgBytes), "<svg") {
		t.Fatalf("expected valid SVG response, got status=%d", svgResp.StatusCode)
	}
	if strings.Contains(string(svgBytes), "\u2014") {
		t.Fatalf("found forbidden em dash in rendered SVG")
	}

	// 4. Verify non-loopback caller cannot spoof internal sidecar address registration.
	spoofReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/internal/register-addresses", bytes.NewReader([]byte(`{"factpulse":"agent1qspoof"}`)))
	spoofReq.Header.Set("X-Forwarded-For", "203.0.113.99")
	spoofResp, err := http.DefaultClient.Do(spoofReq)
	if err != nil {
		t.Fatalf("spoof check failed: %v", err)
	}
	spoofResp.Body.Close()
	if spoofResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for external register-addresses attempt, got %d", spoofResp.StatusCode)
	}
}

func TestBrokerSupportsUAgentTransportAndHTTPGetCreations(t *testing.T) {
	// Mock local Python uAgent bridge + mock HTTP GET bought skill
	bridgeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"reply_text":"{\"action\":\"APPROVE\",\"asset\":\"SOL-USDC\",\"max_risk_pct\":1.5,\"confidence\":0.89,\"summary\":\"Fetch.ai uAgents peer confirmed liquidity depth.\"}","target_address":"agent1qpeerbuilder11111111111111111111111111111111111111111","broker_address":"agent1qbroker","session_id":"s1","protocol_digest":"proto:chat"}`))
	}))
	defer bridgeSrv.Close()

	getSkillSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Query().Get("query") == "" {
			http.Error(w, "expected GET with query param", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":"Fetch.ai Agentverse skill check: delta-neutral basis spread at 12 bps with 1.8% risk cap."}`))
	}))
	defer getSkillSrv.Close()

	cfgPath := filepath.Join(t.TempDir(), "bought.yaml")
	yamlContent := `bought_creations:
  - id: "peer-uagent"
    listing_name: "Peer uAgent Liquidity Oracle"
    seller_handle: "@alice_builder"
    creator_name: "Alice Chen"
    listing_type: "agent"
    credits_paid: 9
    endpoint_url: "uagent://agent1qpeerbuilder11111111111111111111111111111111111111111"
    agent_address: "agent1qpeerbuilder11111111111111111111111111111111111111111"
    fallback_summary: "fallback"
  - id: "peer-get-skill"
    listing_name: "Peer GET Scanner Skill"
    seller_handle: "@bob_builder"
    creator_name: "Bob Patel"
    listing_type: "skill"
    credits_paid: 5
    method: "GET"
    endpoint_url: "` + getSkillSrv.URL + `/scan?query={{prompt}}"
    fallback_summary: "fallback"
`
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0o600); err != nil {
		t.Fatalf("write bought.yaml: %v", err)
	}

	srv, err := NewServer(ServerConfig{
		ListenAddr:            "127.0.0.1:0",
		PublicBaseURL:         "https://pactdesk.example.com",
		UAgentBridgeURL:       bridgeSrv.URL,
		DataDir:               t.TempDir(),
		BoughtConfigPath:      cfgPath,
		SigningSeed:           "uagent-test-seed",
		EnableLive1024Scanner: false,
		EnableLiveVerifiers:   false,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	reqBody, _ := json.Marshal(adapters.RunRequest{
		TaskPrompt: "Assess SOL liquidity and funding carry.",
		Budget:     12000,
	})
	resp, err := http.Post(ts.URL+"/api/v1/clearinghouse/run", "application/json", bytes.NewReader(reqBody))
	if err != nil {
		t.Fatalf("POST clearinghouse: %v", err)
	}
	defer resp.Body.Close()
	var run adapters.ClearinghouseRun
	if err := json.NewDecoder(resp.Body).Decode(&run); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(run.NodeTraces) != 2 {
		t.Fatalf("expected 2 traces, got %d", len(run.NodeTraces))
	}
	if run.NodeTraces[0].UsedFallback || run.NodeTraces[0].TransportUsed != "Fetch-uAgents-ChatProtocol/v0.3" {
		t.Fatalf("expected live uAgent transport without fallback, got %+v", run.NodeTraces[0])
	}
	if run.NodeTraces[1].UsedFallback || run.NodeTraces[1].TransportUsed != "HTTP-REST-GET/v1" {
		t.Fatalf("expected live HTTP GET transport without fallback, got %+v", run.NodeTraces[1])
	}
}

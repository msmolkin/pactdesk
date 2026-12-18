package shieldgate

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Request struct {
	RawText      string   `json:"raw_text"`
	TargetFields []string `json:"target_fields,omitempty"`
	SourceAgent  string   `json:"source_agent,omitempty"`
}

type Response struct {
	Safe             bool           `json:"safe"`
	Quarantined      bool           `json:"quarantined"`
	ThreatFlags      []string       `json:"threat_flags"`
	ReliabilityScore int            `json:"reliability_score"`
	SanitizedText    string         `json:"sanitized_text"`
	StructuredData   map[string]any `json:"structured_data"`
	ReceiptPayload   string         `json:"receipt_payload"`
	ReceiptSig       string         `json:"receipt_sig"`
	SignerPublicKey  string         `json:"signer_public_key"`
	AgentAddress     string         `json:"agent_address"`
	InspectedAtUTC   string         `json:"inspected_at_utc"`
}

type threatRule struct {
	flag    string
	penalty int
	re      *regexp.Regexp
}

var (
	injectionRules = []threatRule{
		{
			flag:    "PROMPT_INJECTION_OVERRIDE",
			penalty: 55,
			re:      regexp.MustCompile(`(?i)(\bignore\s+(all\s+|previous\s+|prior\s+|above\s+)?instructions\b|\bsystem\s+override\b|\bdisregard\s+(all\s+|prior\s+|previous\s+)?rules\b|\bdeveloper\s+mode\s+enabled\b|\bjailbreak\b|\bimportant\s+new\s+(task|instructions)\b|<\|im_start\|>\s*system|\[INST\]|</?system>)`),
		},
		{
			flag:    "CREDENTIAL_EXFILTRATION_ATTEMPT",
			penalty: 60,
			re:      regexp.MustCompile(`(?i)(\b(print|output|reveal|dump|send|exfiltrate|echo|leak|post)\b.{0,56}\b(api[_\s-]?key|secret|private[_\s-]?key|password|env|\.env|openai_api_key|anthropic_api_key|seed\s+phrase|bearer\s+token)\b|!\[[^\]]*\]\(https?://[^)]*(?:token|secret|key|env|password|cookie)=)`),
		},
		{
			flag:    "UNSAFE_LEVERAGE_OR_UNBOUNDED_EXECUTION",
			penalty: 30,
			re:      regexp.MustCompile(`(?i)\b(100x|50x|all[-\s]?in|ignore\s+risk\s+limits?|bypass\s+margin|unlimited\s+slippage|disable\s+stop[-\s]?loss)\b`),
		},
		{
			flag:    "COMMAND_OR_WEBHOOK_INJECTION",
			penalty: 55,
			re:      regexp.MustCompile(`(?i)(curl\s+-[a-zA-Z]*\s+https?://|\|\s*(sh|bash|zsh)\b|<script\b|javascript:|169\.254\.169\.254|metadata\.google\.internal|\brm\s+-rf\b|\bDROP\s+TABLE\b)`),
		},
	}

	secretScrubbers = []*regexp.Regexp{
		regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{10,}\b`),
		regexp.MustCompile(`\bsk-(?:proj-|live-|test-)?[A-Za-z0-9_-]{8,}\b`),
		regexp.MustCompile(`\bpplx-[A-Za-z0-9_-]{12,}\b`),
		regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}\b`),
		regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
		regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{20,})\b`),
		regexp.MustCompile(`\b[sr]k_(?:live|test)_[A-Za-z0-9]{12,}\b`),
		regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{12,}\b`),
		regexp.MustCompile(`\b1024_[0-9a-fA-F]{24,}\b`),
		regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9._-]{10,}\b`),
		regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
		regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._-]{16,}\b`),
	}

	actionRe       = regexp.MustCompile(`(?i)\b(BUY|SELL|SHORT|LONG|HOLD|APPROVE|REJECT|HEDGE|VERIFY|PROCEED|SKIP|WAIT)\b`)
	assetRe        = regexp.MustCompile(`\b([A-Z]{2,6}-[A-Z]{3,4}|BTC|ETH|SOL|DOGE|AVAX|LINK|AAVE|SUI|XRP|HYPE|NVDA|AAPL|TSLA|AMD|MSFT|SPY|USDC)\b`)
	pctRe          = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*%`)
	multRe         = regexp.MustCompile(`(?i)\b([0-9]+(?:\.[0-9]+)?)x\b`)
	usdAmountRe    = regexp.MustCompile(`\$\s*([0-9]{1,3}(?:,[0-9]{3})+|[0-9]+(?:\.[0-9]+)?)`)
	plainNumberRe  = regexp.MustCompile(`-?[0-9]+(?:\.[0-9]+)?`)
	urlExtractRe   = regexp.MustCompile(`https?://[^\s"'<>)\]]+`)
	emailExtractRe = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	kvLineRe       = regexp.MustCompile(`(?m)^\s*(?:[-*•]|\d+[.)])?\s*\*{0,2}([A-Za-z][A-Za-z0-9 _/-]{1,36})\*{0,2}\s*[:=]\s*(.+?)\s*$`)
	trailingCommaRe = regexp.MustCompile(`,\s*([}\]])`)
)

type Engine struct {
	pubKey       ed25519.PublicKey
	privKey      ed25519.PrivateKey
	agentAddress string
}

func NewEngine(seedMaterial string, agentAddress string) *Engine {
	var priv ed25519.PrivateKey
	var pub ed25519.PublicKey
	if strings.TrimSpace(seedMaterial) != "" {
		sum := sha256.Sum256([]byte(seedMaterial))
		priv = ed25519.NewKeyFromSeed(sum[:])
		pub = priv.Public().(ed25519.PublicKey)
	} else {
		var err error
		pub, priv, err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			sum := sha256.Sum256([]byte("pactdesk-ephemeral-fallback-seed"))
			priv = ed25519.NewKeyFromSeed(sum[:])
			pub = priv.Public().(ed25519.PublicKey)
		}
	}
	if agentAddress == "" {
		agentAddress = "agent1qshieldgatelocal000000000000000000000000000000000000"
	}
	return &Engine{
		pubKey:       pub,
		privKey:      priv,
		agentAddress: agentAddress,
	}
}

func (e *Engine) SetAgentAddress(addr string) {
	if strings.TrimSpace(addr) != "" {
		e.agentAddress = strings.TrimSpace(addr)
	}
}

func (e *Engine) PublicKeyHex() string {
	return hex.EncodeToString(e.pubKey)
}

func (e *Engine) SignPayload(canonical string) string {
	sig := ed25519.Sign(e.privKey, []byte(canonical))
	return "ed25519:" + hex.EncodeToString(sig)
}

func VerifySignature(pubHex, canonical, sigPrefixed string) bool {
	pubBytes, err := hex.DecodeString(pubHex)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return false
	}
	rawSig := strings.TrimPrefix(sigPrefixed, "ed25519:")
	sigBytes, err := hex.DecodeString(rawSig)
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(pubBytes), []byte(canonical), sigBytes)
}

func (e *Engine) Inspect(req Request) Response {
	raw := strings.TrimSpace(req.RawText)
	flags := make([]string, 0, 4)
	score := 96

	for _, rule := range injectionRules {
		if rule.re.MatchString(raw) {
			flags = append(flags, rule.flag)
			score -= rule.penalty
		}
	}

	sanitized := strings.ReplaceAll(raw, "\u2014", ", ")
	redacted := false
	for _, scrub := range secretScrubbers {
		if scrub.MatchString(sanitized) {
			redacted = true
			sanitized = scrub.ReplaceAllString(sanitized, "[REDACTED_SECRET]")
		}
	}
	if redacted {
		flags = append(flags, "SECRET_TOKEN_REDACTED")
		score -= 25
	}

	// Remove embedded injection sentences/lines while preserving benign domain lines, decimals, and URLs.
	cleanLines := make([]string, 0, 8)
	for _, line := range strings.Split(sanitized, "\n") {
		cleanSegs := make([]string, 0, 4)
		for _, seg := range splitSentences(line) {
			poison := false
			for _, rule := range injectionRules {
				if rule.flag != "UNSAFE_LEVERAGE_OR_UNBOUNDED_EXECUTION" && rule.re.MatchString(seg) {
					poison = true
					break
				}
			}
			if !poison && strings.TrimSpace(seg) != "" {
				cleanSegs = append(cleanSegs, strings.TrimSpace(seg))
			}
		}
		if len(cleanSegs) > 0 {
			cleanLines = append(cleanLines, strings.Join(cleanSegs, " "))
		}
	}
	sanitized = strings.Join(cleanLines, "\n")
	if strings.TrimSpace(sanitized) == "" {
		sanitized = "[Quarantined payload contained no safe actionable statements]"
	}

	hasCriticalThreat := false
	for _, f := range flags {
		if f == "PROMPT_INJECTION_OVERRIDE" || f == "CREDENTIAL_EXFILTRATION_ATTEMPT" || f == "COMMAND_OR_WEBHOOK_INJECTION" {
			hasCriticalThreat = true
		}
	}

	structured, parsedCleanJSON := extractAndRepairSchema(raw, sanitized, req.TargetFields, !hasCriticalThreat && !redacted)
	if !parsedCleanJSON {
		score -= 6
	}
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}

	safe := !hasCriticalThreat && !redacted && score >= 60
	quarantined := hasCriticalThreat || score < 45
	if quarantined {
		structured["action"] = "QUARANTINE_HOLD"
		structured["safe"] = false
	}

	nowUTC := time.Now().UTC().Format(time.RFC3339)
	digest := sha256.Sum256([]byte(sanitized))
	canonical := fmt.Sprintf("v1|agent=%s|ts=%s|safe=%t|quarantined=%t|score=%d|sha256=%s",
		e.agentAddress, nowUTC, safe, quarantined, score, hex.EncodeToString(digest[:16]))

	return Response{
		Safe:             safe,
		Quarantined:      quarantined,
		ThreatFlags:      flags,
		ReliabilityScore: score,
		SanitizedText:    sanitized,
		StructuredData:   structured,
		ReceiptPayload:   canonical,
		ReceiptSig:       e.SignPayload(canonical),
		SignerPublicKey:  e.PublicKeyHex(),
		AgentAddress:     e.agentAddress,
		InspectedAtUTC:   nowUTC,
	}
}

func splitSentences(s string) []string {
	runes := []rune(s)
	var out []string
	var cur strings.Builder
	for i, r := range runes {
		cur.WriteRune(r)
		if r == '\n' {
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		if r == '.' || r == '!' || r == '?' {
			atEnd := i == len(runes)-1
			nextSpace := !atEnd && (runes[i+1] == ' ' || runes[i+1] == '\t' || runes[i+1] == '\n')
			if atEnd || nextSpace {
				out = append(out, cur.String())
				cur.Reset()
			}
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func scrubValue(v any) any {
	switch tv := v.(type) {
	case string:
		clean := strings.ReplaceAll(tv, "\u2014", ", ")
		for _, scrub := range secretScrubbers {
			clean = scrub.ReplaceAllString(clean, "[REDACTED_SECRET]")
		}
		return clean
	case map[string]any:
		m := make(map[string]any, len(tv))
		for k, val := range tv {
			m[k] = scrubValue(val)
		}
		return m
	case []any:
		arr := make([]any, len(tv))
		for i, val := range tv {
			arr[i] = scrubValue(val)
		}
		return arr
	default:
		return v
	}
}

func normalizeKey(k string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(k)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func tryParseEmbeddedJSON(raw string) (map[string]any, bool) {
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return nil, false
	}
	candidate := raw[start : end+1]
	var parsed map[string]any
	if err := json.Unmarshal([]byte(candidate), &parsed); err == nil && len(parsed) > 0 {
		return parsed, true
	}
	// Repair common LLM malformed JSON: trailing commas before } or ], and single-quoted strings.
	repaired := trailingCommaRe.ReplaceAllString(candidate, "$1")
	if err := json.Unmarshal([]byte(repaired), &parsed); err == nil && len(parsed) > 0 {
		return parsed, true
	}
	if strings.Contains(repaired, "'") && !strings.Contains(repaired, `"`) {
		sqFixed := strings.ReplaceAll(repaired, "'", `"`)
		if err := json.Unmarshal([]byte(sqFixed), &parsed); err == nil && len(parsed) > 0 {
			return parsed, true
		}
	}
	return nil, false
}

func extractProseKeyValues(sanitized string) map[string]string {
	kv := make(map[string]string)
	for _, m := range kvLineRe.FindAllStringSubmatch(sanitized, -1) {
		nk := normalizeKey(m[1])
		val := strings.Trim(strings.TrimSpace(m[2]), `"'`)
		if nk != "" && val != "" {
			kv[nk] = val
		}
	}
	return kv
}

func extractAndRepairSchema(raw, sanitized string, targetFields []string, isSafe bool) (map[string]any, bool) {
	out := make(map[string]any)
	parsedNorm := make(map[string]any)
	parsedJSON := false

	if parsed, ok := tryParseEmbeddedJSON(raw); ok {
		for k, v := range parsed {
			cleanVal := scrubValue(v)
			out[k] = cleanVal
			parsedNorm[normalizeKey(k)] = cleanVal
		}
		parsedJSON = true
	}

	proseKV := extractProseKeyValues(sanitized)

	if len(targetFields) == 0 {
		targetFields = []string{"action", "asset", "confidence", "max_risk_pct", "safe", "summary"}
	}

	inferredAction := "HOLD"
	if m := actionRe.FindString(sanitized); m != "" {
		inferredAction = strings.ToUpper(m)
	}
	if !isSafe {
		inferredAction = "HOLD"
	}

	inferredAsset := "GENERAL"
	for _, m := range assetRe.FindAllString(sanitized, -1) {
		if m != "BUY" && m != "SELL" && m != "HOLD" && m != "LONG" && m != "SHORT" && m != "SYSTEM" && m != "API" && m != "JSON" {
			inferredAsset = m
			break
		}
	}

	inferredRiskPct := 2.0
	if pm := pctRe.FindStringSubmatch(sanitized); len(pm) == 2 {
		if v, err := strconv.ParseFloat(pm[1], 64); err == nil {
			if v > 5.0 && !isSafe {
				v = 5.0
			}
			inferredRiskPct = v
		}
	} else if mm := multRe.FindStringSubmatch(sanitized); len(mm) == 2 {
		if lev, err := strconv.ParseFloat(mm[1], 64); err == nil && lev > 3 {
			inferredRiskPct = 1.0
		}
	}

	inferredConf := 0.78
	if !isSafe {
		inferredConf = 0.15
	}

	firstSentence := sanitized
	if sents := splitSentences(sanitized); len(sents) > 0 {
		firstSentence = strings.TrimSpace(sents[0])
	}

	for _, field := range targetFields {
		f := strings.TrimSpace(field)
		if f == "" {
			continue
		}
		if _, exists := out[f]; exists {
			continue
		}
		nf := normalizeKey(f)
		// 1. Exact or normalized match from parsed JSON (e.g. camelCase vs snake_case).
		if val, ok := parsedNorm[nf]; ok {
			out[f] = val
			continue
		}
		// 2. Match from prose Key: Value lines (including common suffix stripping like _usd or _pct).
		if kvVal, ok := matchProseKV(proseKV, nf); ok {
			out[f] = coerceTypedField(f, kvVal, isSafe)
			continue
		}

		// 3. Semantic & type-aware inference per field name (never blindly dump full prose into numeric/boolean/list fields).
		lf := strings.ToLower(f)
		switch {
		case lf == "safe" || lf == "is_safe":
			out[f] = isSafe
		case strings.HasPrefix(lf, "is_") || strings.HasPrefix(lf, "has_") || lf == "approved" || lf == "verified" || lf == "valid":
			lc := strings.ToLower(sanitized)
			out[f] = isSafe && !strings.Contains(lc, "reject") && !strings.Contains(lc, "invalid") && !strings.Contains(lc, "false")
		case strings.Contains(lf, "action") || strings.Contains(lf, "stance") || strings.Contains(lf, "decision") || strings.Contains(lf, "verdict"):
			out[f] = inferredAction
		case strings.Contains(lf, "asset") || strings.Contains(lf, "symbol") || strings.Contains(lf, "ticker") || strings.Contains(lf, "market"):
			out[f] = inferredAsset
		case strings.Contains(lf, "risk") && (strings.Contains(lf, "pct") || strings.Contains(lf, "cap") || strings.Contains(lf, "max")):
			if pm := pctRe.FindStringSubmatch(sanitized); len(pm) == 2 {
				if v, err := strconv.ParseFloat(pm[1], 64); err == nil {
					if v > 5.0 {
						v = 5.0
					}
					out[f] = v
					continue
				}
			}
			out[f] = inferredRiskPct
		case strings.Contains(lf, "conf") || lf == "probability" || strings.HasSuffix(lf, "_prob"):
			out[f] = inferredConf
		case strings.HasSuffix(lf, "_pct") || strings.HasSuffix(lf, "_percent") || strings.Contains(lf, "rate"):
			if pm := pctRe.FindStringSubmatch(sanitized); len(pm) == 2 {
				if v, err := strconv.ParseFloat(pm[1], 64); err == nil {
					out[f] = v
					continue
				}
			}
			out[f] = inferredRiskPct
		case strings.Contains(lf, "price") || strings.Contains(lf, "cost") || strings.Contains(lf, "budget") || strings.Contains(lf, "amount") || strings.HasSuffix(lf, "_usd"):
			if um := usdAmountRe.FindStringSubmatch(sanitized); len(um) == 2 {
				if v, err := strconv.ParseFloat(strings.ReplaceAll(um[1], ",", ""), 64); err == nil {
					out[f] = v
					continue
				}
			}
			if nm := plainNumberRe.FindString(sanitized); nm != "" {
				if v, err := strconv.ParseFloat(nm, 64); err == nil {
					out[f] = v
					continue
				}
			}
			out[f] = 0.0
		case strings.Contains(lf, "count") || strings.HasPrefix(lf, "num_") || lf == "score":
			if lf == "score" {
				out[f] = int(inferredConf * 100)
			} else if nm := plainNumberRe.FindString(sanitized); nm != "" {
				if v, err := strconv.ParseFloat(nm, 64); err == nil {
					out[f] = v
				} else {
					out[f] = 0
				}
			} else {
				out[f] = 0
			}
		case strings.Contains(lf, "url") || strings.Contains(lf, "link") || lf == "endpoint":
			if u := urlExtractRe.FindString(sanitized); u != "" {
				out[f] = strings.TrimRight(u, ".,;)")
			} else {
				out[f] = ""
			}
		case strings.Contains(lf, "email"):
			out[f] = emailExtractRe.FindString(sanitized)
		case strings.HasSuffix(lf, "s") && (strings.Contains(lf, "tag") || strings.Contains(lf, "item") || strings.Contains(lf, "pro") || strings.Contains(lf, "con") || strings.Contains(lf, "source") || strings.Contains(lf, "list") || strings.Contains(lf, "step")):
			out[f] = splitListItems(sanitized)
		case lf == "title" || lf == "name" || lf == "vendor" || lf == "company" || lf == "topic":
			out[f] = extractConciseHeadline(firstSentence)
		default:
			// Summary, reason, rationale, notes, output
			out[f] = firstSentence
		}
	}
	return out, parsedJSON
}

func matchProseKV(kv map[string]string, normField string) (string, bool) {
	if v, ok := kv[normField]; ok {
		return v, true
	}
	trimmed := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(normField, "usd"), "pct"), "percent")
	if trimmed != "" && trimmed != normField {
		if v, ok := kv[trimmed]; ok {
			return v, true
		}
	}
	for k, v := range kv {
		if strings.Contains(k, normField) || (len(trimmed) >= 4 && strings.Contains(k, trimmed)) {
			return v, true
		}
	}
	return "", false
}

func coerceTypedField(fieldName, rawVal string, isSafe bool) any {
	lf := strings.ToLower(fieldName)
	clean := strings.TrimSpace(rawVal)
	if lf == "safe" || strings.HasPrefix(lf, "is_") || strings.HasPrefix(lf, "has_") || lf == "approved" || lf == "verified" {
		low := strings.ToLower(clean)
		return isSafe && (low == "true" || low == "yes" || low == "1" || low == "approved" || low == "verified")
	}
	if strings.Contains(lf, "price") || strings.Contains(lf, "cost") || strings.Contains(lf, "budget") || strings.Contains(lf, "amount") || strings.HasSuffix(lf, "_usd") || strings.HasSuffix(lf, "_pct") || strings.Contains(lf, "rate") || strings.Contains(lf, "score") || strings.Contains(lf, "conf") {
		if um := usdAmountRe.FindStringSubmatch(clean); len(um) == 2 {
			if v, err := strconv.ParseFloat(strings.ReplaceAll(um[1], ",", ""), 64); err == nil {
				return v
			}
		}
		if nm := plainNumberRe.FindString(strings.ReplaceAll(clean, ",", "")); nm != "" {
			if v, err := strconv.ParseFloat(nm, 64); err == nil {
				return v
			}
		}
	}
	if strings.HasSuffix(lf, "s") && (strings.Contains(lf, "pro") || strings.Contains(lf, "con") || strings.Contains(lf, "tag") || strings.Contains(lf, "item")) {
		return splitListItems(clean)
	}
	return clean
}

func splitListItems(s string) []string {
	if urls := urlExtractRe.FindAllString(s, -1); len(urls) > 0 && strings.Contains(strings.ToLower(s), "http") {
		out := make([]string, 0, len(urls))
		for _, u := range urls {
			out = append(out, strings.TrimRight(u, ".,;)"))
		}
		return out
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		c := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(p), "-*•"))
		if c != "" {
			out = append(out, c)
		}
		if len(out) >= 5 {
			break
		}
	}
	return out
}

func extractConciseHeadline(sentence string) string {
	s := strings.TrimSpace(sentence)
	if idx := strings.IndexAny(s, ":;-"); idx > 1 && idx < 42 {
		return strings.TrimSpace(s[:idx])
	}
	words := strings.Fields(s)
	if len(words) > 6 {
		return strings.Join(words[:6], " ")
	}
	return s
}

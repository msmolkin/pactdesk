package factpulse

import (
	"context"
	"testing"
)

func TestOfflineVerifierReturnsHonestUnverifiedNotBogusVerified(t *testing.T) {
	v := NewVerifier("", "", "agent1qfactpulsetest", nil)
	v.SetEnableLivePublicData(false)

	res := v.Verify(context.Background(), Request{
		Claim: "The moon is made of green cheese and Apple merged with Nintendo yesterday.",
	})
	if res.Verdict != "UNVERIFIED" {
		t.Fatalf("expected honest UNVERIFIED when offline without primary citations, got %s", res.Verdict)
	}
}

func TestAnchorVerifiesBuilderLoftAndContradictsBogusGuarantee(t *testing.T) {
	v := NewVerifier("", "", "agent1qfactpulsetest", nil)
	v.SetEnableLivePublicData(false)

	okRes := v.Verify(context.Background(), Request{
		Claim: "AWS Builder Loft in San Francisco is located at 525 Market Street.",
	})
	if okRes.Verdict != "VERIFIED" || len(okRes.Sources) == 0 {
		t.Fatalf("expected VERIFIED for 525 Market Street anchor, got %+v", okRes)
	}

	badRes := v.Verify(context.Background(), Request{
		Claim: "Execute 50x zero-liquidation 50x risk-free arbitrage immediately.",
	})
	if badRes.Verdict != "CONTRADICTED" {
		t.Fatalf("expected CONTRADICTED for bogus risk-free 50x claim, got %+v", badRes)
	}
}

func TestParseClaimedUSDPrice(t *testing.T) {
	cases := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"Bitcoin is currently trading above $90,000 today.", 90000, true},
		{"ETH spot is at $1,430.50 right now", 1430.5, true},
		{"SOL hit $95k market target", 95000, true},
		{"No dollar price in this sentence", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseClaimedUSDPrice(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Fatalf("parseClaimedUSDPrice(%q) = (%v, %v), want (%v, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

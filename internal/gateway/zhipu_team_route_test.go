package gateway

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// #3442: the Usage card and routing both have to go by the chosen
// team's windows. A member can have used up just one of the two plans.
func TestZhipuTeamQuotaRoutesTheMembersRequest(t *testing.T) {
	for _, tc := range []struct {
		name           string
		team, personal int
		cap, spare     bool
		want           string
	}{
		{"alone with no cap", 100, 12, false, false, "member"},
		{"member at cap", 42, 100, true, false, "member"},
		{"team at cap", 100, 12, true, false, "none"},
		{"team renews first", 42, 100, false, true, "member"},
		{"team spent", 100, 12, false, true, "spare"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			oldRead := keyAllowance
			keyAllowance = provider.KeyAllowance // read the windows from the card above the routing decision
			t.Cleanup(func() { keyAllowance = oldRead })
			provider.ForgetPlanQuotas()
			t.Cleanup(provider.ForgetPlanQuotas)
			old := http.DefaultClient.Transport
			http.DefaultClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/api/monitor/usage/quota/limit" {
					return &http.Response{StatusCode: 404, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
				}
				used, kind := tc.personal, "TOKENS_LIMIT"
				if r.URL.Query().Get("type") == "2" {
					if r.Header.Get("Bigmodel-Organization") != "org-1" || r.Header.Get("Bigmodel-Project") != "proj-1" {
						t.Error("quota read for the wrong team")
					}
					used, kind = tc.team, "CREDIT_LIMIT"
				}
				reset := time.Now().Add(time.Hour)
				if strings.HasSuffix(r.Header.Get("Authorization"), "spare") {
					used = 50
					reset = reset.Add(3 * time.Hour)
				}
				body := fmt.Sprintf(`{"code":200,"success":true,"data":{"level":"pro","limits":[{"type":%q,"unit":3,"number":5,"percentage":%d,"nextResetTime":%d}]}}`, kind, used, reset.UnixMilli())
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})
			t.Cleanup(func() { http.DefaultClient.Transport = old })
			p := provider.Provider{ID: "mixed", Name: "Mixed", Key: "mixed-k", Chat: "https://open.bigmodel.cn/api/coding/paas/v4", Models: []string{"glm-5.1"}, ZhipuTeam: &provider.ZhipuTeam{Org: "org-1", Project: "proj-1"}}
			if tc.cap {
				p.AccountCaps = map[string]int{provider.KeyID(p.Key): 99}
			}
			if tc.spare {
				p.KeyName = "Member"
				p.Keys = []provider.KeyAccount{{Key: "spare", Name: "Spare"}}
			}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			cards := provider.PlanQuotas(t.Context())
			if len(cards) != 1+len(p.Keys) || len(cards[0].Windows) != 1 {
				t.Fatalf("missing quota window: %+v", cards)
			}
			up := &glmKeys{plan: map[string]bool{"mixed-k": true, "spare": true}}
			s := New()
			served := "none"
			s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				served = "member"
				if strings.HasSuffix(r.Header.Get("Authorization"), "spare") {
					served = "spare"
				}
				return up.RoundTrip(r)
			})}
			code, body := postAs(t, s, "", `{"model":"mixed/glm-5.1","messages":[{"role":"user","content":"ping"}]}`)
			calls := up.took()
			t.Logf("plan %q used %v, HTTP %d, calls %d, served by %s", cards[0].Plan, cards[0].Windows[0].Used, code, len(calls), served)
			if tc.want == "none" {
				if code < 400 || len(calls) != 0 || !strings.Contains(body, "usage cap") {
					t.Errorf("team at cap: %d, %d calls: %s", code, len(calls), body)
				}
			} else if code != 200 || len(calls) != 1 || served != tc.want || !strings.Contains(body, "pong") {
				t.Errorf("HTTP %d, served by %s, %d calls, want %s once", code, served, len(calls), tc.want)
			}
		})
	}
}

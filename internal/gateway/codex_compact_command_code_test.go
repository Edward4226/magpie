package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// #5181: Command Code gave only the parameter in its message. There
// was no unsupported_input_item code. The same text in a message worked.
const commandCodeInputOnly = `{"error":{"message":"Command Code: The provider rejected this request (type: invalid_request_error, param: input). (HTTP 400)","type":"invalid_request_error"}}`

func TestCodexCompactCommandCodeInput(t *testing.T) {
	const user = `{"type":"message","role":"user","content":"Two red apples."},`
	const agent = `{"type":"agent_message","author":"/root","recipient":"/root/research","content":[{"type":"input_text","text":"Keep the count."}]},`
	const ref = `{"type":"item_reference","id":"msg_1"},`
	for _, tc := range []struct {
		name, items, reply string
		status             int
		retry              bool
	}{
		{"agent", user + agent, commandCodeInputOnly, 400, true},
		{"one hop", user + agent, strings.Replace(commandCodeInputOnly, " (HTTP 400)", "", 1), 400, true},
		{"reference with text", user + ref, commandCodeInputOnly, 400, true},
		{"message alone", user, commandCodeInputOnly, 400, false},
		{"words inside a message", `{"type":"message","role":"user","content":"agent_message item_reference"},`, commandCodeInputOnly, 400, false},
		{"empty history after flattening", ref, commandCodeInputOnly, 400, false},
		{"nonempty code", user + agent, strings.Replace(commandCodeInputOnly, `"type":"invalid_request_error"`, `"type":"invalid_request_error","code":"invalid_image"`, 1), 400, false},
		{"other provider", user + agent, strings.Replace(commandCodeInputOnly, "Command Code: ", "Another: ", 1), 400, false},
		{"another parameter", user + agent, strings.Replace(commandCodeInputOnly, "param: input", "param: tools", 1), 400, false},
		{"another input failure", user + agent, `{"error":{"message":"Invalid input","type":"invalid_request_error","param":"input"}}`, 400, false},
		{"unauthorized", user + agent, commandCodeInputOnly, 401, false},
		{"forbidden", user + agent, commandCodeInputOnly, 403, false},
		{"limited", user + agent, commandCodeInputOnly, 429, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{t: t, reply: wholeSummary(provider.Responses)}
			f.refuse = func(b []byte) (int, string) {
				if !strings.Contains(string(b), "This is the conversation so far") {
					return tc.status, tc.reply
				}
				return 0, ""
			}
			setup(t, provider.Responses, f)
			body := `{"model":"fake/m1","stream":true,"store":false,"prompt_cache_key":"compact-input","input":[` + tc.items + `{"type":"compaction_trigger"}]}`
			s := New()
			if !tc.retry {
				rec := codexPostTo(s, body)
				// The gateway may itself retry a rate limit. It must never
				// turn any of these into a text summary.
				if rec.Code != tc.status || strings.Contains(string(f.got), "This is the conversation so far") || tc.status == 400 && f.calls != 1 {
					t.Fatalf("HTTP %d, %d calls, want original %d", rec.Code, f.calls, tc.status)
				}
				return
			}
			for i := range compactFailsMost + 1 {
				rec := codexPostTo(s, body)
				if rec.Code != 200 || compactedText(t, rec.Body.String()) != "SUMMARY" || f.calls != 2*(i+1) {
					t.Fatalf("try %d: HTTP %d, %d calls, want the model's summary after one retry", i+1, rec.Code, f.calls)
				}
			}
			if !commandCodeTakes(t, f.got) || !strings.Contains(string(f.got), "Two red apples.") || strings.Contains(tc.items, agent) && !strings.Contains(string(f.got), "Keep the count.") {
				t.Fatalf("lost the task or kept a refused item: %s", f.got)
			}
		})
	}
}

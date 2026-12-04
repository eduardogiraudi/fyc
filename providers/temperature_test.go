package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"fyc/reasoning"
	"fyc/types"
)

func TestStreamChatTemperaturePolicy(t *testing.T) {
	cases := []struct {
		name   string
		create func(temperature float64) Provider
		nested bool
	}{
		{"chat", func(temperature float64) Provider {
			return NewOpenAICompatibleProvider("https://example.test/v1", "", "model", "test", temperature, false, "")
		}, false},
		{"responses", func(temperature float64) Provider {
			return NewOpenAIResponsesCompatibleProvider("https://example.test/v1", "", "model", "test", temperature, false, "")
		}, false},
		{"anthropic", func(temperature float64) Provider {
			return NewAnthropicProvider("https://example.test", "", "model", "test", temperature)
		}, false},
		{"gemini", func(temperature float64) Provider { return NewGeminiProvider("test-key", "model", temperature) }, true},
	}
	previous := providerHTTPClient
	t.Cleanup(func() { providerHTTPClient = previous })
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, temperature := range []float64{0.7, 0, -1} {
				for _, forbids := range []bool{false, true} {
					for _, mode := range []reasoning.Mode{reasoning.ModeDefault, reasoning.ModeOff, reasoning.ModeEffort} {
						var body map[string]any
						providerHTTPClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
							if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
								return nil, err
							}
							stream := "data: [DONE]\n\n"
							if tc.name == "anthropic" {
								stream = "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
							}
							return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(stream))}, nil
						})}
						p := tc.create(temperature)
						profile := &reasoning.Profile{ForbidsTemperature: forbids, Always: map[string]any{"testMarker": true}}
						if tc.nested {
							profile.Always["generationConfig.thinkingConfig.includeThoughts"] = true
						}
						p.(interface {
							SetReasoning(reasoning.Intent, *reasoning.Profile)
						}).SetReasoning(reasoning.Intent{Mode: mode, Effort: "high"}, profile)
						if _, err := p.StreamChat(context.Background(), []types.Message{{Role: "user", Content: "hi"}}, nil, NewSilentOutputSink()); err != nil {
							t.Fatal(err)
						}
						if body["testMarker"] != true {
							t.Fatalf("reasoning plan was not applied: %v", body)
						}
						generation := body
						if tc.nested {
							generation = body["generationConfig"].(map[string]any)
							thinking := generation["thinkingConfig"].(map[string]any)
							if thinking["includeThoughts"] != true {
								t.Fatalf("omission lost Gemini thinking config: %v", body)
							}
						}
						// A negative temperature is the "omit" sentinel: nothing may
						// travel. Zero is a real value and must be sent.
						wantSent := temperature >= 0 && !forbids
						value, sent := generation["temperature"]
						if sent != wantSent {
							t.Fatalf("temperature=%v mode=%v forbids=%v: sent=%v (%v)", temperature, mode, forbids, sent, value)
						}
						if sent && value != temperature {
							t.Fatalf("temperature=%v sent as %v", temperature, value)
						}
					}
				}
			}
		})
	}
}

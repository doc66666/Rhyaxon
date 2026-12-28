//go:build mesh && plantrial

package rhyax

import (
	"context"
	"net/http"
	"net/http/httptrace"
)

// Only available in the opt-in comparison build. Observe the production
// adapter without substituting a Model or changing its request body.
type PlanTrialReceipt = responseReceipt

// Use the previous eager tool surface only in isolated comparison trials.
func (m *ChatModel) EagerMCPTrial() { m.eagerMCP = true }

func (m *ChatModel) ObservePlanTrial(begin func([]byte) func(PlanTrialReceipt), written func()) {
	m.beginResponses = func(_ context.Context, b []byte) (func(responseReceipt), error) {
		return begin(b), nil
	}
	if written != nil {
		m.client.Transport = trialWriteObserver{written}
	}
}

type trialWriteObserver struct{ written func() }

func (o trialWriteObserver) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path == "/responses" || req.URL.Path == "/v1/responses" {
		trace := &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				o.written()
			}
		}}
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	}
	return http.DefaultTransport.RoundTrip(req)
}

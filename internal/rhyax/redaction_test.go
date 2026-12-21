package rhyax

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestModelSubmissionRedactsWithoutMutatingCall(t *testing.T) {
	dummy := strings.Repeat("x", 28)
	sample := "ghp_" + dummy
	args := `{"path":"ok","api_key":"` + dummy + `"}`
	msgs := []wireMessage{
		{Role: "user", Content: "Bearer " + dummy},
		{Role: "assistant", Reasoning: sample, Calls: []toolCall{{ID: "call1", Function: functionCall{Name: "inspect", Arguments: args}}}},
		{Role: "tool", ToolID: "call1", Content: "report " + sample},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		var got struct {
			Messages []wireMessage `json:"messages"`
		}
		if err != nil || strings.Contains(string(raw), dummy) || json.Unmarshal(raw, &got) != nil || len(got.Messages) != 3 || len(got.Messages[1].Calls) != 1 || !json.Valid([]byte(got.Messages[1].Calls[0].Function.Arguments)) || got.Messages[2].ToolID != "call1" || r.Header.Get("Authorization") != "Bearer local-test" {
			t.Error("invalid provider request")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()
	model := ChatModel{endpoint: srv.URL, key: "local-test", client: srv.Client()}
	_, err := model.request(t.Context(), map[string]any{"messages": msgs}, nil, &Usage{})
	if err != nil || msgs[1].Calls[0].Function.Arguments != args || msgs[2].Content != "report "+sample {
		t.Fatal(err)
	}
}

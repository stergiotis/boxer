package llm

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// contextSize is the model's context size and where it came from.
type contextSize struct {
	tokens int32
	source string
}

// probeWait bounds the one request the probe makes.
const probeWait = 5 * time.Second

// contextFields are the fields OpenAI-compatible servers put the context
// size in on their model list, best first: the size the model is loaded
// with before the size it supports. The model list of the OpenAI API
// itself carries none, and the size then stays unknown.
var contextFields = []string{
	"loaded_context_length", // LM Studio
	"max_model_len",         // vLLM
	"context_length",        // OpenRouter, LM Studio
	"context_window",
	"max_context_length",
	"n_ctx",
	"meta.n_ctx",
	ContextFieldTrained, // llama.cpp: the size it was trained with
}

// ContextFieldTrained is the model-list field that names the size a model
// was trained with, not the size it is loaded with: a ceiling, read last.
// llama.cpp names the loaded size on its own props endpoint instead, which
// the probe asks next (llamaPropsField); failing that, the trained size
// stands and the host says so, since a trigger set from it never fires
// on a server loaded with less.
const ContextFieldTrained = "meta.n_ctx_train"

// llamaPropsField is where llama.cpp's GET /props carries the loaded size.
const llamaPropsField = "default_generation_settings.n_ctx"

// StatesField is the member of a model's entry on the model list in which
// a server says how many named states it keeps at once (ADR-0420
// (proposed) §SD1, §SD7): a whole number of 1 or more.
const StatesField = "states"

// statesSourceEndpoint is a lane's states number as its server reported
// it.
const statesSourceEndpoint = "endpoint: " + StatesField

// probeLane asks the endpoint's model list once, off the caller's
// goroutine, for what the deployment did not set: the model's context
// size, and how many states the server keeps. A failure leaves both
// unknown and is logged; a server that names no states leaves that number
// unknown, which limits nothing.
func (inst *Service) probeLane(l *lane, wantContext bool, wantStates bool) {
	ctx, cancel := context.WithTimeout(inst.base, probeWait)
	defer cancel()
	entry, err := fetchModelEntry(ctx, http.DefaultClient, l.cfg.Endpoint, l.cfg.ApiKey, l.cfg.Model)
	if err != nil {
		inst.log.Debug().Err(err).Str("lane", l.id).Msg("llm: the endpoint's model list did not answer; the context size and the lane's states are unknown")
		return
	}
	if wantStates {
		if n := statesOfEntry(entry); n > 0 {
			l.states.Store(n)
			inst.log.Info().Str("lane", l.id).Int32("states", n).Msg("llm: the endpoint says how many states it keeps; set " + StatesVariable(l.id) + " to this host's share where the server is shared")
		}
	}
	if !wantContext {
		return
	}
	tokens, field := contextOfEntry(ctx, http.DefaultClient, l.cfg.Endpoint, l.cfg.ApiKey, entry)
	switch {
	case tokens <= 0:
		inst.log.Debug().Msg("llm: the endpoint's model list names no context size; set BOXER_LLM_CONTEXT_TOKENS")
	case field == ContextFieldTrained:
		l.context.Store(&contextSize{tokens: tokens, source: "endpoint: " + field})
		inst.log.Warn().Str("lane", l.id).Int32("tokens", tokens).Msg("llm: the endpoint names only the size the model was trained with, not the size it is loaded with; a server loaded with less fails a turn before compaction triggers. Set BOXER_LLM_CONTEXT_TOKENS to the loaded size")
	default:
		l.context.Store(&contextSize{tokens: tokens, source: "endpoint: " + field})
	}
}

// ProbeStates reads from the model list of the OpenAI-compatible endpoint
// how many named states its server keeps at once: [StatesField] on the
// entry whose id is model, or on the only entry. 0 and no error when the
// server does not say.
func ProbeStates(ctx context.Context, hc *http.Client, endpoint string, apiKey string, model string) (states int32, err error) {
	entry, err := fetchModelEntry(ctx, hc, endpoint, apiKey, model)
	if err != nil {
		return
	}
	return statesOfEntry(entry), nil
}

// statesOfEntry is entry's states number, 0 for an entry that names none
// or names something that is not a whole number of 1 or more.
func statesOfEntry(entry map[string]any) (states int32) {
	if n, ok := entry[StatesField].(float64); ok && n >= 1 && n < 1<<31 && n == float64(int32(n)) {
		states = int32(n)
	}
	return
}

// ProbeContextTokens reads model's context size from the model list of the
// OpenAI-compatible endpoint (GET <endpoint>/models): the entry whose id is
// model, or the only entry when there is one. It returns the size and the
// field it was read from; 0 and no error when the list names none.
func ProbeContextTokens(ctx context.Context, hc *http.Client, endpoint string, apiKey string, model string) (tokens int32, field string, err error) {
	entry, err := fetchModelEntry(ctx, hc, endpoint, apiKey, model)
	if err != nil {
		return
	}
	tokens, field = contextOfEntry(ctx, hc, endpoint, apiKey, entry)
	return
}

// contextOfEntry is the context size a model's entry names and the field
// it was read from, 0 for an entry that names none.
func contextOfEntry(ctx context.Context, hc *http.Client, endpoint string, apiKey string, entry map[string]any) (tokens int32, field string) {
	for _, f := range contextFields {
		var v any = entry
		for _, part := range strings.Split(f, ".") {
			m, ok := v.(map[string]any)
			if !ok {
				v = nil
				break
			}
			v = m[part]
		}
		if n, ok := v.(float64); ok && n > 0 && n < 1<<31 {
			if f == ContextFieldTrained {
				if loaded, ok := probeLlamaProps(ctx, hc, endpoint, apiKey); ok {
					return loaded, "props: " + llamaPropsField
				}
			}
			return int32(n), f
		}
	}
	return
}

// fetchModelEntry reads the model list (GET <endpoint>/models) and returns
// the entry whose id is model, or the only entry when there is one; nil
// when the list has neither.
func fetchModelEntry(ctx context.Context, hc *http.Client, endpoint string, apiKey string, model string) (entry map[string]any, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(endpoint, "/")+"/models", nil)
	if err != nil {
		err = eh.Errorf("llm: model list request: %w", err)
		return
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := hc.Do(req)
	if err != nil {
		err = eh.Errorf("llm: model list: %w", err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		err = eb.Build().Int("status", resp.StatusCode).Errorf("llm: model list: the endpoint did not answer 200")
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		err = eh.Errorf("llm: model list: %w", err)
		return
	}
	var list struct {
		Data []map[string]any `json:"data"`
	}
	if err = json.Unmarshal(body, &list); err != nil {
		err = eh.Errorf("llm: model list is not the expected JSON: %w", err)
		return
	}
	for _, e := range list.Data {
		if id, _ := e["id"].(string); id == model {
			return e, nil
		}
	}
	if len(list.Data) == 1 {
		entry = list.Data[0]
	}
	return
}

// probeLlamaProps reads the loaded context size from llama.cpp's props
// endpoint, which sits beside the OpenAI-compatible prefix: <base>/props
// for an endpoint of <base>/v1. Any failure is no size; the caller keeps
// what the model list said.
func probeLlamaProps(ctx context.Context, hc *http.Client, endpoint string, apiKey string) (tokens int32, ok bool) {
	base := strings.TrimSuffix(strings.TrimSuffix(endpoint, "/"), "/v1")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/props", nil)
	if err != nil {
		return
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return
	}
	var props map[string]any
	if json.Unmarshal(body, &props) != nil {
		return
	}
	var v any = props
	for _, part := range strings.Split(llamaPropsField, ".") {
		m, isMap := v.(map[string]any)
		if !isMap {
			return
		}
		v = m[part]
	}
	if n, isNum := v.(float64); isNum && n > 0 && n < 1<<31 {
		return int32(n), true
	}
	return
}

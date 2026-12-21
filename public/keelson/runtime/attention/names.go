package attention

import (
	"context"
	"slices"
	"sync"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// SubjectName tells the host a conversation's title.
const SubjectName = SubjectPrefix + "name"

// maxNames bounds the titles kept; the one told longest ago goes first.
const maxNames = 256

// Names are the conversations' titles as their apps report them, so what
// waits says which conversation it belongs to, whichever service holds it
// (ADR-0431 §SD10). A title is the app's text, a model's at times: what draws
// it marks it as a quotation. An app names its own conversations only.
type Names struct {
	mu     sync.Mutex
	titles map[nameKey]string
	order  []nameKey
}

type nameKey struct {
	app          app.AppIdT
	conversation string
}

// Set keeps title for sender's conversation; an empty title is not one.
func (inst *Names) Set(sender app.AppIdT, conversation string, title string) {
	if inst == nil || conversation == "" || title == "" {
		return
	}
	k := nameKey{app: sender, conversation: conversation}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.titles == nil {
		inst.titles = make(map[nameKey]string, 8)
	}
	if _, has := inst.titles[k]; has {
		inst.order = slices.DeleteFunc(inst.order, func(x nameKey) bool { return x == k })
	}
	inst.titles[k] = clip(title, MaxLabelRunes)
	inst.order = append(inst.order, k)
	if len(inst.order) > maxNames {
		delete(inst.titles, inst.order[0])
		inst.order = slices.Delete(inst.order, 0, 1)
	}
}

// Of is the title of sender's conversation, empty when none was told.
func (inst *Names) Of(sender app.AppIdT, conversation string) string {
	if inst == nil {
		return ""
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.titles[nameKey{app: sender, conversation: conversation}]
}

type wireName struct {
	V            uint8  `json:"v"`
	Conversation string `json:"conversation"`
	Title        string `json:"title,omitempty"`
}

// Name tells the host the title of a conversation of the calling app.
func Name(ctx context.Context, bus app.BusI, conversation string, title string) (err error) {
	payload, err := buscodec.Encode(wireName{V: wireVersion, Conversation: conversation, Title: title})
	if err != nil {
		return
	}
	if _, err = bus.Request(ctx, SubjectName, payload); err != nil {
		err = eh.Errorf("name: %w", err)
	}
	return
}

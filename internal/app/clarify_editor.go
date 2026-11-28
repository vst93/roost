package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func clarifySubmit(key ui.Key, mods ui.Modifiers) bool {
	return key == ui.KeyEnter && (mods == ui.Ctrl || mods == ui.Cmd)
}

// The key callback sees the native editor's latest text before its next binding
// pass. Use it for that field only; never trim the payload or borrow another
// request's inputs. Existing snapshot/selection/modal guards remain authoritative.
func (a *App) submitClarify(ask core.Ask, form *answerForm, field, text string) {
	if form == nil || a.answerForms[ask.Key()] != form || form.stale ||
		a.navigationBlocked() || a.readingFocus || !a.hasSel || a.selected != requestSession(ask) || !a.client.AskMatches(ask) {
		return
	}
	if st := a.answers[ask.Key()]; st != nil && st.busy {
		return
	}
	valid := false
	for _, q := range ask.Questions {
		if q.ID == field && len(q.Options) == 0 && !q.Multi {
			valid = true
		}
	}
	if !valid || ask.Kind != core.AskClarify {
		return
	}
	*a.askField(askFieldKey(ask.Key(), field)) = text
	values := make(map[string]string, len(ask.Questions))
	for _, q := range ask.Questions {
		v := *a.askField(askFieldKey(ask.Key(), q.ID))
		if q.Multi || strings.TrimSpace(v) == "" {
			return
		}
		values[q.ID] = v
	}
	a.answerAsk(ask, "", values, "")
}

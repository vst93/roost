package app

import (
	"context"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

type modelOptionCache struct {
	options []core.ModelOption
	err     string
	at      time.Time
}

const modelCacheTTL = 60 * time.Second

func (a *App) modelManager(k core.SessionKey) bool {
	conn, ok := a.client.Conn(k.Source)
	if !ok || conn.Adapter == nil {
		return false
	}
	_, ok = conn.Adapter.(adapter.ModelManager)
	return ok
}

func (a *App) fetchModels(k core.SessionKey, open *ui.Signal[bool], options *ui.Signal[[]core.ModelOption], busy *ui.Signal[bool], errSig *ui.Signal[string]) {
	conn, ok := a.client.Conn(k.Source)
	if !ok || conn.Adapter == nil {
		return
	}
	if _, ok := conn.Adapter.(adapter.ModelManager); !ok {
		return
	}
	session, ok := a.client.Session(k)
	if !ok {
		return
	}
	if cached, ok := a.modelCache[k]; ok && time.Since(cached.at) < modelCacheTTL {
		options.Set(cached.options)
		errSig.Set(cached.err)
		return
	}
	busy.Set(true)
	errSig.Set("")
	cl := a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		list, err := cl.Models(ctx, session)
		errText := ""
		if err != nil {
			if adapter.IsUnsupported(err) {
				errText = ""
			} else {
				errText = err.Error()
			}
		}
		a.update(func() {
			if a.client != cl {
				return
			}
			if a.modelCache == nil {
				a.modelCache = map[core.SessionKey]modelOptionCache{}
			}
			a.modelCache[k] = modelOptionCache{options: list, err: errText, at: time.Now()}
			if open.Peek() {
				options.Set(list)
				busy.Set(false)
				errSig.Set(errText)
			}
		})
	}()
}

func (a *App) setModel(k core.SessionKey, opt core.ModelOption) {
	session, ok := a.client.Session(k)
	if !ok {
		return
	}
	cl := a.client
	name := opt.Name
	if name == "" {
		name = opt.ID
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		err := cl.SetModel(ctx, session, opt.ID)
		a.update(func() {
			if a.client != cl {
				return
			}
			if err != nil {
				a.toastErr(err.Error())
				return
			}
			if a.modelCache != nil {
				delete(a.modelCache, k)
			}
			a.toast(name)
			a.refresh()
		})
	}()
}

type modelPickerKey struct {
	options string
	busy    bool
	err     string
}

func modelOptionsSignature(list []core.ModelOption) string {
	var b []byte
	for _, opt := range list {
		b = append(b, opt.ID...)
		b = append(b, '|')
		b = append(b, opt.Name...)
		b = append(b, '|')
		b = append(b, opt.Provider...)
		if opt.Current {
			b = append(b, '!')
		}
		b = append(b, ';')
	}
	return string(b)
}

func (a *App) modelPickerView(k core.SessionKey, open *ui.Signal[bool], options *ui.Signal[[]core.ModelOption], busy *ui.Signal[bool], errSig *ui.Signal[string]) {
	ui.DynamicOn(func() modelPickerKey {
		list := options.Get()
		return modelPickerKey{options: modelOptionsSignature(list), busy: busy.Get(), err: errSig.Get()}
	}, func(key modelPickerKey) {
		if key.err != "" {
			ui.Column().Style(style.Gap(Space4)).Children(func() {
				ui.Text(S("composer.modelsFailed")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2))
				ui.Text(key.err).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(3))
			})
			return
		}
		list := options.Peek()
		if key.busy {
			ui.Text(S("composer.modelsLoading")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
			return
		}
		if len(list) == 0 {
			ui.Text(S("composer.modelsEmpty")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3))
			return
		}
		ui.ScrollView().Style(style.MaxHeight(220), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Gap(Space4), style.Width(style.Fill)).Children(func() {
				for _, opt := range list {
					a.modelPickerRow(k, opt, open)
				}
			})
		})
	})
}

func (a *App) modelPickerRow(k core.SessionKey, opt core.ModelOption, open *ui.Signal[bool]) {
	name := opt.Name
	if name == "" {
		name = opt.ID
	}
	label := name
	if opt.Provider != "" {
		label += " · " + opt.Provider
	}
	row := ui.Row().Style(style.Width(style.Fill), style.MinHeight(32), style.Padding(0, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(label).Tooltip(opt.Description)
	if opt.Current {
		row.Style(style.Background(a.pal.Selected))
	}
	row.Children(func() {
		if opt.Current {
			ui.Icon(icon("check")).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.AccentText), style.NoShrink(true))
		}
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(0)).Children(func() {
			ui.Text(name).Style(style.FontSize(12), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			if opt.Provider != "" || opt.ID != name {
				sub := opt.Provider
				if opt.ID != name {
					if sub != "" {
						sub += " · "
					}
					sub += opt.ID
				}
				ui.Text(sub).Style(style.FontSize(10), style.TextColor(a.pal.Text3), style.MaxLines(1), style.Ellipsis("…"))
			}
		})
	})
	if opt.Current {
		row.OnClick(func() { open.Set(false) })
	} else {
		row.OnClick(func() {
			open.Set(false)
			a.setModel(k, opt)
		})
	}
}

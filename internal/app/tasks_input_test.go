package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// A phone's task create form must keep its body TextArea mounted across
// background polling (host counts, task list changes) and across the keyboard
// resizing the viewport. Remounting it would replace the platform text client
// and lose the input method's composition; on a rebuild the title's autofocus
// used to steal the focus back from the description.
func TestPhoneTaskCreateFormKeepsBodyInputAcrossRefreshAndKeyboard(t *testing.T) {
	svc, _, _ := cardMenuMockServer(t, []tasks.Task{{ID: "t1", SpaceID: "sp1", Title: "One", State: tasks.StateQueued}})
	a := newTasksMockApp(t, svc, "list")
	a.platform = "ios"
	a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo"}}
	a.refreshTasks()
	waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading })
	a.openTaskCreate()
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	body, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.field.body"))
	if !ok {
		t.Fatal("task body field missing")
	}
	if tt.Focused(S("tasks.field.titleOptional")) {
		t.Fatal("phone create form autofocused the title")
	}
	tt.ClickAt(body.Bounds.Center())
	tt.Frame()
	tt.Type("draft ")
	st := tt.TextInputState()
	if !st.Active || st.Client == nil {
		t.Fatalf("body field not focused: %+v", st)
	}
	client := st.Client
	client.SetMarkedText(nil, "语音", ui.TextInputRange{Start: 2, End: 2})
	tt.Frame()
	if _, marked := client.MarkedRange(); !marked {
		t.Fatal("test client did not keep the composition")
	}
	// A background poll updates host counts and the list: the form must stay
	// mounted and keep the description focused with its composition.
	a.tasks.host = &tasks.Host{ID: "h1", Active: 2, Queued: 3}
	a.tasks.list = append(a.tasks.list, tasks.Task{ID: "t2", SpaceID: "sp1", Title: "Two", State: tasks.StateDone})
	a.bump()
	tt.Frame()
	if after := tt.TextInputState(); !after.Active || after.Client != client {
		t.Fatalf("poll remade or unfocused the body field: active=%v sameClient=%v titleFocused=%v",
			after.Active, after.Client == client, tt.Focused(S("tasks.field.titleOptional")))
	}
	if _, marked := client.MarkedRange(); !marked {
		t.Fatal("poll dropped the input method composition")
	}
	// The keyboard shortening the viewport must not rebuild the form either.
	tt.Resize(390, 380)
	tt.Frame()
	if after := tt.TextInputState(); !after.Active || after.Client != client {
		t.Fatalf("resize remade or unfocused the body field: active=%v sameClient=%v titleFocused=%v",
			after.Active, after.Client == client, tt.Focused(S("tasks.field.titleOptional")))
	}
	if _, marked := client.MarkedRange(); !marked {
		t.Fatal("resize dropped the input method composition")
	}
	// Deleting inside the description keeps the focus there instead of
	// jumping back to the title field.
	tt.Key(0, ui.KeyBackspace)
	tt.Key(0, ui.KeyBackspace)
	if tt.Focused(S("tasks.field.titleOptional")) {
		t.Fatal("backspace in the body jumped the focus to the title")
	}
	if after := tt.TextInputState(); !after.Active || after.Client != client {
		t.Fatalf("backspace lost the body focus: active=%v sameClient=%v", after.Active, after.Client == client)
	}
	client.ReplaceText(nil, "语音输入。")
	tt.Frame()
	if got := a.tasks.bodySig.Peek(); got != "draft 语音输入。" {
		t.Fatalf("committed voice input = %q", got)
	}
}

// Typing in the task search field must not remake the page on every
// keystroke: the search input keeps its platform text client while the list
// below filters.
func TestTasksSearchKeepsInputAcrossTypingAndRefresh(t *testing.T) {
	for _, tc := range []struct {
		name   string
		phone  bool
		width  float32
		height float32
	}{
		{name: "desktop", width: 1240, height: 820},
		{name: "phone", phone: true, width: 390, height: 844},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _ := cardMenuMockServer(t, []tasks.Task{
				{ID: "t1", SpaceID: "sp1", Title: "Alpha", State: tasks.StateQueued},
				{ID: "t2", SpaceID: "sp1", Title: "Beta", State: tasks.StateQueued},
			})
			a := newTasksMockApp(t, svc, "list")
			if tc.phone {
				a.platform = "ios"
			}
			a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo"}}
			a.refreshTasks()
			waitForApp(t, a, func() bool { return a.tasks != nil && !a.tasks.loading })
			tt := ui.NewTester(a.View, tc.width, tc.height)
			tt.Frame()
			search, ok := tt.AccessByRole(ui.RoleTextField, S("tasks.search"))
			if !ok {
				t.Fatal("search field missing")
			}
			tt.ClickAt(search.Bounds.Center())
			tt.Frame()
			tt.Type("alp")
			st := tt.TextInputState()
			if !st.Active || st.Client == nil {
				t.Fatalf("search not focused: %+v", st)
			}
			client := st.Client
			client.SetMarkedText(nil, "ha", ui.TextInputRange{Start: 2, End: 2})
			tt.Frame()
			a.tasks.host = &tasks.Host{ID: "h1", Active: 1, Queued: 2}
			a.bump()
			tt.Frame()
			if after := tt.TextInputState(); !after.Active || after.Client != client {
				t.Fatalf("typing or refresh remade the search field: active=%v sameClient=%v",
					after.Active, after.Client == client)
			}
			if _, marked := client.MarkedRange(); !marked {
				t.Fatal("refresh dropped the search input composition")
			}
			client.UnmarkText()
			tt.Frame()
			if after := tt.TextInputState(); !after.Active || after.Client != client {
				t.Fatalf("committing search text remade the field: active=%v sameClient=%v",
					after.Active, after.Client == client)
			}
			if !tt.HasText("Alpha") || tt.HasText("Beta") {
				t.Fatalf("search did not filter the list; query=%q texts = %q", a.tasks.query, tt.Texts())
			}
		})
	}
}

// The task/space/agent forms keep their focused inputs while non-typing state
// (delivery/agent selection, folder browser, repository inspection, model
// catalog, polling) changes.
func TestTaskFormsKeepFocusedInputsAcrossSelectionsAndRefresh(t *testing.T) {
	svc, _, _ := cardMenuMockServer(t, []tasks.Task{{ID: "t1", SpaceID: "sp1", Title: "One", State: tasks.StateQueued}})
	a := newTasksMockApp(t, svc, "list")
	a.tasks.spaces = []tasks.Space{{ID: "sp1", Name: "demo"}}
	_ = a.View
	tv := ui.NewTester(a.View, 1240, 820)

	// Create dialog: choosing delivery and polling keep the title focused.
	a.openTaskCreate()
	tv.Frame()
	title, ok := tv.AccessByRole(ui.RoleTextField, S("tasks.field.titleOptional"))
	if !ok {
		t.Fatal("create title field missing")
	}
	tv.ClickAt(title.Bounds.Center())
	tv.Frame()
	tv.Type("T")
	st := tv.TextInputState()
	if !st.Active || st.Client == nil {
		t.Fatalf("title not focused: %+v", st)
	}
	client := st.Client
	a.tasks.newDelivery = "auto"
	a.tasks.host = &tasks.Host{ID: "h1", Active: 1}
	a.bump()
	tv.Frame()
	if after := tv.TextInputState(); !after.Active || after.Client != client {
		t.Fatalf("delivery change or refresh remade the create dialog: active=%v sameClient=%v",
			after.Active, after.Client == client)
	}
	a.closeTaskCreate()

	// Space form: repository inspection and the model catalog keep the
	// directory field focused.
	a.openSpaceForm("new")
	tv.Frame()
	dir, ok := tv.AccessByRole(ui.RoleTextField, S("tasks.space.dir"))
	if !ok {
		t.Fatal("space dir field missing")
	}
	tv.ClickAt(dir.Bounds.Center())
	tv.Frame()
	st = tv.TextInputState()
	if !st.Active || st.Client == nil {
		t.Fatalf("space dir not focused: %+v", st)
	}
	client = st.Client
	a.tasks.sf.inspectBusy = true
	a.tasks.sf.repo = &tasks.RepoInfo{IsRepo: true, Branch: "main", Branches: []string{"main"}}
	a.tasks.sf.models = []string{"m1", "m2"}
	a.tasks.sf.modelsFor = "pi"
	a.tasks.sf.modelsBusy = false
	a.bump()
	tv.Frame()
	if after := tv.TextInputState(); !after.Active || after.Client != client {
		t.Fatalf("space inspection/models remade the form: active=%v sameClient=%v",
			after.Active, after.Client == client)
	}
	a.closeSpaceForm()

	// Agent form: agents ready/model catalog changes keep the name field.
	a.openAgentForm(nil)
	tv.Frame()
	name, ok := tv.AccessByRole(ui.RoleTextField, S("tasks.agent.name"))
	if !ok {
		t.Fatal("agent name field missing")
	}
	tv.ClickAt(name.Bounds.Center())
	tv.Frame()
	st = tv.TextInputState()
	if !st.Active || st.Client == nil {
		t.Fatalf("agent name not focused: %+v", st)
	}
	client = st.Client
	a.tasks.agentModels = []string{"m1"}
	a.tasks.agentModelsFor = "pi"
	a.bump()
	tv.Frame()
	if after := tv.TextInputState(); !after.Active || after.Client != client {
		t.Fatalf("agent model catalog remade the form: active=%v sameClient=%v",
			after.Active, after.Client == client)
	}
	a.closeAgentForm()
}

package tasks

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestSpaceReplyLanguageRoundTripAndValidation(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sp, err := st.CreateSpace(ctx, Space{
		Name: "demo", BaseDir: t.TempDir(), Agent: "pi", TargetBranch: "main",
		ReplyLanguage: "  中文  ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if sp.ReplyLanguage != "中文" {
		t.Fatalf("created reply_language = %q, want 中文", sp.ReplyLanguage)
	}
	got, err := st.GetSpace(ctx, sp.ID)
	if err != nil || got.ReplyLanguage != "中文" {
		t.Fatalf("stored reply_language = %q err=%v", got.ReplyLanguage, err)
	}

	got.ReplyLanguage = "  English  "
	updated, err := st.UpdateSpace(ctx, got)
	if err != nil || updated.ReplyLanguage != "English" {
		t.Fatalf("updated reply_language = %q err=%v", updated.ReplyLanguage, err)
	}

	blank, err := st.CreateSpace(ctx, Space{
		Name: "blank", BaseDir: t.TempDir(), Agent: "pi", TargetBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	if blank.ReplyLanguage != "" {
		t.Fatalf("unset reply_language = %q, want empty", blank.ReplyLanguage)
	}

	long := Space{
		Name: "long", BaseDir: t.TempDir(), Agent: "pi", TargetBranch: "main",
		ReplyLanguage: strings.Repeat("语", 101),
	}
	_, err = st.CreateSpace(ctx, long)
	var ve ValidationError
	if !errors.As(err, &ve) || ve.Field != "reply_language" {
		t.Fatalf("long reply_language err = %v, want validation error", err)
	}
}

func TestPromptPinsConfiguredReplyLanguage(t *testing.T) {
	ws := Workspace{Path: "/tmp/ws", Branch: "task-1"}
	base := Space{TargetBranch: "main", Delivery: "none"}
	task := Task{Title: "Explain auth", Delivery: "none"}

	plain := buildPrompt(task, base, ws)
	if strings.Contains(plain, "Reply language") || strings.Contains(plain, "Reply in") {
		t.Fatalf("empty reply language should not add a rule:\n%s", plain)
	}

	base.ReplyLanguage = "中文"
	configured := buildPrompt(task, base, ws)
	if !strings.Contains(configured, "Reply language: 中文") || !strings.Contains(configured, "Reply in 中文") {
		t.Fatalf("configured reply language missing from prompt:\n%s", configured)
	}
	if !strings.Contains(configured, "You are handling a task") {
		t.Fatalf("base prompt should stay in English:\n%s", configured)
	}

	continuation := buildContinuationPrompt(task, base, ws, "补充", nil)
	if !strings.Contains(continuation, "Reply language: 中文") {
		t.Fatalf("continuation prompt missing reply language:\n%s", continuation)
	}
	conflict := buildConflictPrompt(base, Run{Workspace: ws})
	if !strings.Contains(conflict, "Reply language: 中文") {
		t.Fatalf("conflict prompt missing reply language:\n%s", conflict)
	}
	if follow := withReplyLanguage(buildFollowUpPrompt("补充"), base.ReplyLanguage); !strings.Contains(follow, "Reply in 中文") {
		t.Fatalf("follow-up prompt missing reply language: %q", follow)
	}
}

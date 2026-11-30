package i18n

import "testing"

// The window is bilingual, and the fallback (a missing Chinese key shows the
// English sentence) is quiet enough to hide a gap for months: four palette keys
// were English-only until R27, and nothing failed. This gate is the loud one.
//
// It is a set comparison, not a translation review: wording is a person's
// judgement, but a key that exists in one language and not the other is always
// a defect.
func TestBothLanguagesCarryTheSameKeys(t *testing.T) {
	onlyEN, onlyZH := []string{}, []string{}
	seen := map[string]bool{}
	for k := range en {
		seen[k] = true
		if _, ok := zh[k]; !ok {
			onlyEN = append(onlyEN, k)
		}
	}
	for k := range zh {
		if _, ok := en[k]; !ok {
			onlyZH = append(onlyZH, k)
		}
	}
	if len(onlyEN) > 0 {
		t.Errorf("%d key(s) have English text but no Chinese: %v", len(onlyEN), sorted(onlyEN))
	}
	if len(onlyZH) > 0 {
		t.Errorf("%d key(s) have Chinese text but no English: %v", len(onlyZH), sorted(onlyZH))
	}
	if len(en) < 600 || len(zh) < 600 {
		t.Fatalf("only %d/%d keys; the tables were read wrong, not shrunk", len(en), len(zh))
	}
	t.Logf("%d keys in both languages", len(en))
}

// An empty string is worse than a missing key: the fallback never fires, so the
// line is drawn blank.
func TestNoLanguageHasAnEmptyMessage(t *testing.T) {
	for name, table := range map[string]map[string]string{"en": en, "zh": zh} {
		for k, v := range table {
			if v == "" {
				t.Errorf("%s[%q] is empty; the fallback only works on a missing key", name, k)
			}
		}
	}
}

// S falls back key -> English -> the key itself, and the fallback is what makes
// a gap invisible in the window. Pin the order so a future rewrite cannot turn a
// missing key into a blank line.
func TestMissingKeyFallsBackInOrder(t *testing.T) {
	Set(ZH)
	defer Set(EN)
	const key = "readingFocus.failed"
	if got := S(key); got != zh[key] {
		t.Errorf("S(%q) = %q in Chinese, want %q", key, got, zh[key])
	}
	// A key in English only (constructed here, not added to the table) must show
	// its English text rather than the raw key.
	en["__test.en.only"] = "English only"
	defer delete(en, "__test.en.only")
	if got := S("__test.en.only"); got != "English only" {
		t.Errorf("S of an English-only key = %q, want the English text", got)
	}
	if got := S("__test.not.a.key"); got != "__test.not.a.key" {
		t.Errorf("S of an unknown key = %q, want the key itself", got)
	}
}

func sorted(in []string) []string {
	for i := 1; i < len(in); i++ {
		for j := i; j > 0 && in[j] < in[j-1]; j-- {
			in[j], in[j-1] = in[j-1], in[j]
		}
	}
	return in
}

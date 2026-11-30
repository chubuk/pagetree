package pagetree

import "testing"

func TestMenuSplitAndLabels(t *testing.T) {
	eng, _ := newThemeEngine(t)
	// 7 menu pages with short labels + one news item (adds "Блог" slot).
	for i := 0; i < 7; i++ {
		rel := "pages/p" + string(rune('a'+i)) + ".md"
		meta := &PageMeta{Title: "Long Title " + string(rune('a'+i)), MenuTitle: "P" + string(rune('a'+i)), Menu: true, Order: i}
		if err := eng.store.WritePage(rel, []byte("# x"), meta); err != nil {
			t.Fatal(err)
		}
	}
	if err := eng.store.WritePage("news/n.md", []byte("# n"), &PageMeta{Title: "N", Date: "2026-11-01"}); err != nil {
		t.Fatal(err)
	}

	m := eng.cachedMenu()
	if !m.HasNews {
		t.Error("HasNews should be true")
	}
	if len(m.Visible)+len(m.More) != 7 {
		t.Errorf("visible+more = %d, want 7", len(m.Visible)+len(m.More))
	}
	// With news: budget=5 → 4 visible + 3 more.
	if len(m.Visible) != 4 || len(m.More) != 3 {
		t.Errorf("visible=%d more=%d, want 4/3", len(m.Visible), len(m.More))
	}
	if m.Visible[0].Title != "Pa" {
		t.Errorf("label = %q, want short menu_title Pa", m.Visible[0].Title)
	}
}

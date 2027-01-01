package search

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	q, err := Parse(`status:open -priority:p3 component:"code editor" crash on save`)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(q.Filters["status"], []string{"open"}) {
		t.Errorf("status filter = %v", q.Filters["status"])
	}
	if !reflect.DeepEqual(q.Filters["component"], []string{"code editor"}) {
		t.Errorf("quoted value not kept together: %v", q.Filters["component"])
	}
	if !reflect.DeepEqual(q.Excludes["priority"], []string{"p3"}) {
		t.Errorf("exclude = %v", q.Excludes["priority"])
	}
	if q.Text != "crash on save" {
		t.Errorf("text = %q", q.Text)
	}
}

func TestParseErrors(t *testing.T) {
	for _, s := range []string{"owner:bob", "status:"} {
		if _, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) should fail", s)
		}
	}
}

func TestEmptyQueryMatchesAll(t *testing.T) {
	q, _ := Parse("   ")
	if _, ok := q.toOpenSearch()["match_all"]; !ok {
		t.Error("empty query should be match_all")
	}
}

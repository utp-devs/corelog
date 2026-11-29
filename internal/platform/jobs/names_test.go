package jobs

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestParseNamesIgnoresBlanksAndCase(t *testing.T) {
	if got := ParseNames(""); len(got) != 0 {
		t.Fatalf("empty value gave %v", got.Sorted())
	}
	got := ParseNames(" Audit , ,sessions,,AUDIT ")
	if want := []string{"audit", "sessions"}; !slices.Equal(got.Sorted(), want) {
		t.Fatalf("ParseNames = %v, want %v", got.Sorted(), want)
	}
	if !got.Has("audit") || got.Has("webhooks") {
		t.Fatal("Has reports the wrong names")
	}
	var nilSet NameSet
	if nilSet.Has("audit") {
		t.Fatal("a nil set must have no names")
	}
}

func TestRunRulesSkipsDisabledAndKeepsTheOthers(t *testing.T) {
	var ran []string
	rule := func(name string) Rule {
		return Rule{Name: name, Run: func(context.Context) error {
			ran = append(ran, name)
			return nil
		}}
	}
	err := RunRules(context.Background(), ParseNames("b"), rule("a"), rule("b"), rule("c"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "c"}; !slices.Equal(ran, want) {
		t.Fatalf("ran %v, want %v", ran, want)
	}
}

func TestRunRulesStopsAtFirstError(t *testing.T) {
	boom := errors.New("boom")
	calls := 0
	err := RunRules(context.Background(), nil,
		Rule{Name: "first", Run: func(context.Context) error { calls++; return boom }},
		Rule{Name: "second", Run: func(context.Context) error { calls++; return nil }},
	)
	if !errors.Is(err, boom) || calls != 1 {
		t.Fatalf("err=%v calls=%d, want the first error and one call", err, calls)
	}
}

package engine

import (
	"context"
	"slices"
	"strings"
	"testing"
)

type fake struct {
	started, removed []string
	have             []Container
}

func (f *fake) Start(_ context.Context, r Runner) error {
	f.started = append(f.started, r.Name)
	return nil
}

func (f *fake) Remove(_ context.Context, name string) error {
	f.removed = append(f.removed, name)
	return nil
}

func (f *fake) List(context.Context) ([]Container, error) { return f.have, nil }

func TestByOS(t *testing.T) {
	linux, mac := &fake{have: []Container{{Name: "a"}}}, &fake{have: []Container{{Name: "b"}}}
	engines := ByOS{"linux": linux, "macos": mac}
	ctx := t.Context()
	if err := engines.Start(ctx, Runner{Name: "l"}); err != nil {
		t.Fatal(err)
	}
	if err := engines.Start(ctx, Runner{Name: "m", OS: "macos"}); err != nil {
		t.Fatal(err)
	}
	if err := engines.Start(ctx, Runner{Name: "w", OS: "windows"}); err == nil || !strings.Contains(err.Error(), "no windows guests") {
		t.Fatalf("windows: %v", err)
	}
	if !slices.Equal(linux.started, []string{"l"}) || !slices.Equal(mac.started, []string{"m"}) {
		t.Fatalf("started linux %v, macos %v", linux.started, mac.started)
	}
	if err := engines.Remove(ctx, "x"); err != nil || len(linux.removed) != 1 || len(mac.removed) != 1 {
		t.Fatalf("remove: %v, %v %v", err, linux.removed, mac.removed)
	}
	all, err := engines.List(ctx)
	if err != nil || len(all) != 2 || all[0].Name != "a" || all[1].Name != "b" {
		t.Fatalf("list: %v %v", all, err)
	}
}

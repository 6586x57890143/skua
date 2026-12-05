package check

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/6586x57890143/cygnet/link"
	"github.com/disgoorg/snowflake/v2"
)

func ask(t *testing.T, m *Module, ctx context.Context, from, body string) (any, error) {
	t.Helper()
	return m.Answer(ctx, link.Call{From: from, Method: Method, Body: []byte(body)})
}

func code(err error) link.Code {
	if le, ok := errors.AsType[*link.Error](err); ok {
		return le.Code
	}
	return ""
}

func TestAnswer(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	var since time.Time
	m := New(func(g snowflake.ID) bool { return g == 3 }, func(_ context.Context, g snowflake.ID, s time.Time, users []snowflake.ID) (map[snowflake.ID]int, error) {
		since = s
		out := map[snowflake.ID]int{}
		for _, u := range users {
			out[u] = int(u)
		}
		return out, nil
	})
	m.now = func() time.Time { return now }
	out, err := ask(t, m, context.Background(), "cygnet", `{"guild":"3","days":30,"users":["5","6"]}`)
	if a := out.(Answer); err != nil || a.Active["5"] != 5 || a.Active["6"] != 6 || !since.Equal(now.Add(-30*24*time.Hour)) {
		t.Fatalf("%+v %v %v", out, err, since)
	}
	for body, want := range map[string]link.Code{
		`{"guild":"4","days":30,"users":["5"]}`: link.Denied,
		`{"guild":"x","days":30,"users":["5"]}`: link.Invalid,
		`{"guild":"3","days":0,"users":["5"]}`:  link.Invalid,
		`{"guild":"3","days":91,"users":["5"]}`: link.Invalid,
		`{"guild":"3","days":30,"users":["x"]}`: link.Invalid,
	} {
		if _, err := ask(t, m, context.Background(), "cygnet", body); code(err) != want {
			t.Errorf("%s: %v, want %s", body, err, want)
		}
	}
	if _, err := ask(t, m, context.Background(), "merlin", `{"guild":"3","days":30,"users":["5"]}`); code(err) != link.Denied {
		t.Errorf("another bird: %v", err)
	}
	// Still reading when cygnet stops waiting: busy, ask later.
	m.count = func(ctx context.Context, _ snowflake.ID, _ time.Time, _ []snowflake.ID) (map[snowflake.ID]int, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ask(t, m, ctx, "cygnet", `{"guild":"3","days":30,"users":["5"]}`); code(err) != link.Busy {
		t.Errorf("still reading: %v", err)
	}
	m.count = func(context.Context, snowflake.ID, time.Time, []snowflake.ID) (map[snowflake.ID]int, error) {
		return nil, errors.New("index down")
	}
	if _, err := ask(t, m, context.Background(), "cygnet", `{"guild":"3","days":30,"users":["5"]}`); err == nil {
		t.Error("index down, answered")
	}
}

func TestModule(t *testing.T) {
	m := New(nil, nil)
	if m.Name() != Name || m.Perms() != 0 || m.Commands() != nil || m.Want().Required != 0 || m.Help().Line == "" {
		t.Fatal(m.Name())
	}
}

package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestSettingRoundTrip(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	if _, err := st.GetSetting(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetSetting missing = %v, want ErrNotFound", err)
	}

	if err := st.SetSetting(ctx, "k", "v1"); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	got, err := st.GetSetting(ctx, "k")
	if err != nil {
		t.Fatalf("GetSetting: %v", err)
	}
	if got != "v1" {
		t.Errorf("value = %q, want v1", got)
	}

	if err := st.SetSetting(ctx, "k", "v2"); err != nil {
		t.Fatalf("SetSetting overwrite: %v", err)
	}
	got, err = st.GetSetting(ctx, "k")
	if err != nil || got != "v2" {
		t.Fatalf("after overwrite = %q, %v", got, err)
	}
}

func TestGetOrCreateSetting(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	calls := 0
	gen := func() (string, error) {
		calls++
		return fmt.Sprintf("secret-%d", calls), nil
	}

	first, err := st.GetOrCreateSetting(ctx, "secret", gen)
	if err != nil {
		t.Fatalf("first GetOrCreateSetting: %v", err)
	}
	if first != "secret-1" || calls != 1 {
		t.Fatalf("first = %q after %d calls", first, calls)
	}

	second, err := st.GetOrCreateSetting(ctx, "secret", gen)
	if err != nil {
		t.Fatalf("second GetOrCreateSetting: %v", err)
	}
	if second != first {
		t.Errorf("second = %q, want %q", second, first)
	}
	if calls != 1 {
		t.Errorf("generator called %d times, want 1", calls)
	}
}

func TestGetOrCreateSettingSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/settings.db"

	st, err := Open(path, DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx := context.Background()
	first, err := st.GetOrCreateSetting(ctx, "secret", func() (string, error) { return "abc", nil })
	if err != nil {
		t.Fatalf("GetOrCreateSetting: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	st2, err := Open(path, DefaultOptions())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()

	second, err := st2.GetOrCreateSetting(ctx, "secret", func() (string, error) { return "different", nil })
	if err != nil {
		t.Fatalf("GetOrCreateSetting after reopen: %v", err)
	}
	if second != first {
		t.Errorf("secret changed across restart: %q -> %q", first, second)
	}
}

// TestGetOrCreateSettingConcurrent covers the first-start race: every caller
// must observe the same winning value, never its own losing candidate.
func TestGetOrCreateSettingConcurrent(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	const callers = 8
	start := make(chan struct{})
	results := make([]string, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = st.GetOrCreateSetting(ctx, "secret", func() (string, error) {
				return fmt.Sprintf("candidate-%d", i), nil
			})
		}(i)
	}
	close(start)
	wg.Wait()

	want := results[0]
	if want == "" {
		t.Fatal("GetOrCreateSetting returned an empty value")
	}
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("caller %d error: %v", i, errs[i])
		}
		if results[i] != want {
			t.Errorf("caller %d got %q, want %q", i, results[i], want)
		}
	}
	stored, err := st.GetSetting(ctx, "secret")
	if err != nil {
		t.Fatalf("GetSetting: %v", err)
	}
	if stored != want {
		t.Errorf("stored value = %q, want %q", stored, want)
	}
}

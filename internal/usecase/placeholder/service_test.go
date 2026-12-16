package placeholder

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"epsgen/internal/domain"
	domainplaceholder "epsgen/internal/domain/placeholder"
	"epsgen/internal/render"
)

type countingRepo struct {
	mu        sync.Mutex
	rules     []domainplaceholder.Rule
	delay     time.Duration
	listCalls atomic.Int32
	fail      error
}

func (c *countingRepo) List(context.Context) ([]domainplaceholder.Rule, error) {
	c.listCalls.Add(1)
	if c.fail != nil {
		return nil, c.fail
	}
	if c.delay > 0 {
		time.Sleep(c.delay)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]domainplaceholder.Rule{}, c.rules...), nil
}

func (c *countingRepo) Insert(_ context.Context, rule domainplaceholder.Rule) (domainplaceholder.Rule, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rule.ID = int64(len(c.rules) + 1)
	c.rules = append(c.rules, rule)
	return rule, nil
}

func (c *countingRepo) Update(_ context.Context, id int64, rule domainplaceholder.Rule) (domainplaceholder.Rule, error) {
	rule.ID = id
	return rule, nil
}

func (c *countingRepo) Delete(context.Context, int64) error {
	return nil
}

func templateRule() domainplaceholder.Rule {
	return domainplaceholder.Rule{
		Name:        "autotest_string",
		Category:    "custom",
		Description: "autotest template",
		Rule:        []byte(`{"type":"template","value":"AUTOTEST_{rand.alnum:8}&FA&F"}`),
	}
}

func TestOverridesAreLoadedOnceUnderConcurrency(t *testing.T) {
	repo := &countingRepo{rules: []domainplaceholder.Rule{templateRule()}, delay: 25 * time.Millisecond}
	service := New(repo, nil)

	const parallel = 16
	var wg sync.WaitGroup
	errs := make(chan error, parallel)
	for i := 0; i < parallel; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := service.Overrides(context.Background()); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("overrides: %v", err)
	}
	if calls := repo.listCalls.Load(); calls != 1 {
		t.Fatalf("repository was queried %d times, want 1", calls)
	}
}

func TestInvalidateForcesReload(t *testing.T) {
	repo := &countingRepo{rules: []domainplaceholder.Rule{templateRule()}}
	service := New(repo, nil)

	if _, err := service.Overrides(context.Background()); err != nil {
		t.Fatalf("first load: %v", err)
	}
	service.Invalidate()
	if _, err := service.Overrides(context.Background()); err != nil {
		t.Fatalf("second load: %v", err)
	}
	if calls := repo.listCalls.Load(); calls != 2 {
		t.Fatalf("repository was queried %d times, want 2", calls)
	}
}

func TestCompiledOverridesRenderCustomRule(t *testing.T) {
	repo := &countingRepo{rules: []domainplaceholder.Rule{templateRule()}}
	service := New(repo, nil)

	compiled, err := service.Compiled(context.Background())
	if err != nil {
		t.Fatalf("compiled: %v", err)
	}
	value := render.NewWithOverrides(1, compiled).Value("autotest_string")
	if len(value) == 0 || value == "autotest_string" {
		t.Fatalf("custom rule was not applied: %q", value)
	}
}

func TestMissingStorageYieldsEmptyOverrides(t *testing.T) {
	repo := &countingRepo{fail: domain.ErrUnavailable}
	service := New(repo, nil)

	overrides, err := service.Overrides(context.Background())
	if err != nil {
		t.Fatalf("overrides: %v", err)
	}
	if len(overrides) != 0 {
		t.Fatalf("overrides = %+v, want empty", overrides)
	}

	items, err := service.List(context.Background(), "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) == 0 {
		t.Fatal("system placeholders should still be listed without storage")
	}
}

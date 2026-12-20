package scheduler

import (
	"context"
	"testing"
	"time"

	"muse2api/internal/model"
	"muse2api/internal/storage"
)

func openTestStore(t *testing.T) *storage.Store {
	t.Helper()
	s, err := storage.Open(t.TempDir(), []byte("01234567890123456789012345678901"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestPoolNoEligibleAccountFailsFast(t *testing.T) {
	s := openTestStore(t)
	a, _ := s.AddAccount("a", map[string]string{"hatch_sess": "s", "hatch_vml": "v", "hatch_native_auth_device": "d"}, nil)
	_, _ = s.UpdateAccount(a.ID, func(a *model.Account) error { a.Enabled = false; return nil })
	p := NewPool(s, 1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := p.Acquire(ctx); err == nil {
		t.Fatal("disabled account was scheduled")
	}
}

func TestPoolSkipsExpiredAccount(t *testing.T) {
	s := openTestStore(t)
	a, _ := s.AddAccount("a", map[string]string{"hatch_sess": "s", "hatch_vml": "v", "hatch_native_auth_device": "d"}, nil)
	_, _ = s.UpdateAccount(a.ID, func(a *model.Account) error {
		a.Status = model.AccountActive
		a.ExpiresAt = time.Now().Add(-time.Minute).Unix()
		return nil
	})
	p := NewPool(s, 1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := p.Acquire(ctx); err == nil {
		t.Fatal("expired account was scheduled")
	}
}

func TestPoolLimits(t *testing.T) {
	s := openTestStore(t)
	a, _ := s.AddAccount("a", map[string]string{"hatch_sess": "s", "hatch_vml": "v", "hatch_native_auth_device": "d"}, nil)
	_, _ = s.UpdateAccount(a.ID, func(a *model.Account) error { a.Status = model.AccountActive; return nil })
	p := NewPool(s, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	lease, err := p.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Acquire(ctx); err == nil {
		t.Fatal("global limit ignored")
	}
	lease.Release()
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if _, err := p.Acquire(ctx2); err != nil {
		t.Fatal(err)
	}
}

func TestPoolAcceptsTwoCoreCookieAccount(t *testing.T) {
	s := openTestStore(t)
	a, err := s.AddAccount("two", map[string]string{"hatch_sess": "s", "hatch_vml": "v"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateAccount(a.ID, func(a *model.Account) error {
		a.Status = model.AccountActive
		a.ExpiresAt = time.Now().Add(time.Hour).Unix()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p := NewPool(s, 1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	lease, err := p.Acquire(ctx)
	if err != nil {
		t.Fatalf("two-cookie account was not eligible: %v", err)
	}
	lease.Release()
}

func activeQuotaAccount(t *testing.T, s *storage.Store, quota *model.Quota, stopOnWeekly bool) model.Account {
	t.Helper()
	a, err := s.AddAccount("quota", map[string]string{"hatch_sess": "s", "hatch_vml": "v", "hatch_native_auth_device": "d"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateAccount(a.ID, func(a *model.Account) error {
		a.Status = model.AccountActive
		a.Quota = quota
		a.StopOnWeeklyExhausted = stopOnWeekly
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestPoolSkipsWeeklyQuotaExhausted(t *testing.T) {
	s := openTestStore(t)
	activeQuotaAccount(t, s, &model.Quota{Found: true, WeeklyUsedPct: 100, WeeklyResetsAt: time.Now().Add(time.Hour).Unix()}, true)
	p := NewPool(s, 1)
	if p.EligibleCount() != 0 {
		t.Fatalf("weekly exhausted account counted as eligible: %d", p.EligibleCount())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if lease, err := p.Acquire(ctx); err == nil {
		lease.Release()
		t.Fatal("weekly exhausted account was scheduled")
	}
}

func TestPoolRecoversAfterWeeklyResetTime(t *testing.T) {
	s := openTestStore(t)
	activeQuotaAccount(t, s, &model.Quota{Found: true, WeeklyUsedPct: 100, WeeklyResetsAt: time.Now().Add(-time.Second).Unix()}, true)
	p := NewPool(s, 1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	lease, err := p.Acquire(ctx)
	if err != nil {
		t.Fatalf("account not scheduled after reset time: %v", err)
	}
	lease.Release()
}

func TestPoolRecoversWhenQuotaSyncShowsRemaining(t *testing.T) {
	s := openTestStore(t)
	a := activeQuotaAccount(t, s, &model.Quota{Found: true, WeeklyUsedPct: 100}, true)
	p := NewPool(s, 1)
	if p.EligibleCount() != 0 {
		t.Fatal("exhausted account should start skipped")
	}
	if _, err := s.UpdateAccount(a.ID, func(a *model.Account) error {
		a.Quota = &model.Quota{Found: true, WeeklyUsedPct: 81}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p.Wake()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	lease, err := p.Acquire(ctx)
	if err != nil {
		t.Fatalf("account not restored after quota sync: %v", err)
	}
	lease.Release()
}

func TestPoolManualDisableNotRestoredByQuotaRecovery(t *testing.T) {
	s := openTestStore(t)
	a := activeQuotaAccount(t, s, &model.Quota{Found: true, WeeklyUsedPct: 100}, true)
	if _, err := s.UpdateAccount(a.ID, func(a *model.Account) error {
		a.Enabled = false
		a.Status = model.AccountDisabled
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p := NewPool(s, 1)
	if _, err := s.UpdateAccount(a.ID, func(a *model.Account) error {
		a.Quota = &model.Quota{Found: true, WeeklyUsedPct: 10, WeeklyResetsAt: time.Now().Add(-time.Minute).Unix()}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p.Wake()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if lease, err := p.Acquire(ctx); err == nil {
		lease.Release()
		t.Fatal("manually disabled account was restored")
	}
	got, err := s.GetAccount(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled || got.Status != model.AccountDisabled {
		t.Fatalf("manual disable was overwritten: enabled=%v status=%s", got.Enabled, got.Status)
	}
}

func TestPoolUnknownQuotaNotStopped(t *testing.T) {
	for _, tc := range []struct {
		name  string
		quota *model.Quota
	}{
		{"unsynced nil", nil},
		{"found false", &model.Quota{Found: false, WeeklyUsedPct: 100}},
		{"weekly missing defaults", &model.Quota{Found: true}},
		{"weekly remaining", &model.Quota{Found: true, WeeklyUsedPct: 99}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTestStore(t)
			activeQuotaAccount(t, s, tc.quota, true)
			p := NewPool(s, 1)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			lease, err := p.Acquire(ctx)
			if err != nil {
				t.Fatalf("unknown/available quota account was stopped: %v", err)
			}
			lease.Release()
		})
	}
}

func TestPoolWeeklyStopDefaultOff(t *testing.T) {
	s := openTestStore(t)
	a, err := s.AddAccount("default-off", map[string]string{"hatch_sess": "s", "hatch_vml": "v"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.StopOnWeeklyExhausted {
		t.Fatal("stop_on_weekly_exhausted must default to false")
	}
	if _, err := s.UpdateAccount(a.ID, func(a *model.Account) error {
		a.Status = model.AccountActive
		a.Quota = &model.Quota{Found: true, WeeklyUsedPct: 100, WeeklyResetsAt: time.Now().Add(time.Hour).Unix()}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p := NewPool(s, 1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	lease, err := p.Acquire(ctx)
	if err != nil {
		t.Fatalf("default-off account should still be scheduled: %v", err)
	}
	lease.Release()
}

func TestPoolExhaustedQuotaNotSkippedWhenSwitchOff(t *testing.T) {
	s := openTestStore(t)
	a := activeQuotaAccount(t, s, &model.Quota{Found: true, WeeklyUsedPct: 100, WeeklyResetsAt: time.Now().Add(time.Hour).Unix()}, false)
	p := NewPool(s, 1)
	if p.EligibleCount() != 1 {
		t.Fatalf("switch-off account counted ineligible: %d", p.EligibleCount())
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	lease, err := p.Acquire(ctx)
	if err != nil {
		t.Fatalf("switch-off exhausted account was skipped: %v", err)
	}
	if lease.Account.ID != a.ID {
		t.Fatalf("scheduled wrong account: %s", lease.Account.ID)
	}
	lease.Release()
}

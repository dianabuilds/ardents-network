package execution

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestCapabilityLifetimeIndependentOfCalendar(t *testing.T) {
	for _, surface := range []Surface{Administration, Connection} {
		t.Run(string(surface), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				principal := [32]byte{2}
				now := time.Date(2050, 1, 1, 0, 0, 0, 0, time.UTC)
				owner, err := New(Config{ID: [32]byte{1}, Clock: func() time.Time { return now },
					Grants: []Grant{{Principal: principal, Surface: surface}}})
				if err != nil {
					t.Fatal(err)
				}
				defer owner.Close()
				issue := func() [32]byte {
					t.Helper()
					capability, err := owner.Admit(principal, surface)
					if err != nil {
						t.Fatal(err)
					}
					return capability
				}
				consume := func(capability [32]byte) (Receipt, error) {
					if surface == Administration {
						return owner.Consume(capability, principal, surface)
					}
					session, receipt, err := owner.Activate(t.Context(), capability, principal, surface)
					if session != nil {
						session.Release()
					}
					return receipt, err
				}
				current, stale, unused := issue(), issue(), issue()
				time.Sleep(capabilityLifetime)
				receipt, err := consume(current)
				if err != nil || receipt.IssuedAt != now.UnixNano() || receipt.ExpiresAt != now.Add(capabilityLifetime).UnixNano() {
					t.Fatal("exact lifetime or original receipt changed", err)
				}
				time.Sleep(time.Nanosecond)
				if _, err := consume(stale); err == nil {
					t.Error("frozen calendar extended pending capability")
				}
				if owner.Active() != 0 {
					t.Error("frozen calendar held expired capacity")
				}
				now = now.AddDate(-50, 0, 0)
				if _, err := consume(unused); err == nil {
					t.Error("calendar rollback revived expired capability")
				}
				if _, err := consume(stale); err == nil {
					t.Error("replay after rollback")
				}
				if _, err := consume(issue()); err != nil {
					t.Fatal("fresh capability after correction", err)
				}
			})
		})
	}
}

func TestDrainKeepsOriginalTimerAcrossCalendarRollback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		principal := [32]byte{2}
		now := time.Date(2050, 1, 1, 0, 0, 0, 0, time.UTC)
		owner, err := New(Config{ID: [32]byte{1}, Clock: func() time.Time { return now },
			Grants: []Grant{{Principal: principal, Surface: Connection, PermitDrain: true}}})
		if err != nil {
			t.Fatal(err)
		}
		defer owner.Close()
		capID, err := owner.Admit(principal, Connection)
		if err != nil {
			t.Fatal(err)
		}
		session, _, err := owner.Activate(t.Context(), capID, principal, Connection)
		if err != nil {
			t.Fatal(err)
		}
		end := now.Add(5 * time.Second)
		if err := owner.DrainUntil(Connection, end); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		now = now.AddDate(-50, 0, 0)
		if err := owner.DrainUntil(Connection, end.Add(-time.Second)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if session.Context().Err() == nil || owner.Active() != 0 {
			t.Fatal("repeated drain extended original physical deadline")
		}
	})
}

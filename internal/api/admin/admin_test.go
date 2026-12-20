package admin_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nlunga/tempora/internal/api/admin"
	"github.com/nlunga/tempora/internal/api/apitest"
	"github.com/nlunga/tempora/internal/api/audit"
)

const key = "0123456789abcdef0123456789abcdef-admin-key"

func setup(t *testing.T) (*admin.Service, *apitest.Env, *audit.Log) {
	t.Helper()
	env := apitest.New(t)
	log := audit.New(env.Store).WithClock(env.Clock.Now)
	svc, err := admin.New(env.Store, log, admin.DefaultConfig, key)
	if err != nil {
		t.Fatal(err)
	}
	return svc.WithClock(env.Clock.Now), env, log
}

func actions(t *testing.T, log *audit.Log) []string {
	t.Helper()
	evs, err := log.Recent(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(evs))
	for i, e := range evs {
		out[i] = e.Action
	}
	slices.Sort(out)
	return out
}

func TestCreateAndLogin(t *testing.T) {
	svc, _, log := setup(t)
	ctx := context.Background()
	u, err := svc.CreateUser(ctx, "cli", "Alice", "correct horse battery", admin.RoleAdmin)
	if err != nil || u.Username != "alice" {
		t.Fatalf("create: %+v %v", u, err)
	}
	if _, err := svc.CreateUser(ctx, "cli", "ALICE", "another long password", admin.RoleViewer); !errors.Is(err, admin.ErrExists) {
		t.Errorf("duplicate: %v", err)
	}
	for _, bad := range []struct{ name, pw, role string }{
		{"ab", "correct horse battery", admin.RoleAdmin}, {"bob", "short", admin.RoleAdmin}, {"bob", "correct horse battery", "root"},
	} {
		if _, err := svc.CreateUser(ctx, "cli", bad.name, bad.pw, bad.role); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}

	token, got, err := svc.Login(ctx, " alice ", "correct horse battery", "")
	if err != nil || got.Role != admin.RoleAdmin || len(token) != 43 {
		t.Fatalf("login: %v", err)
	}
	if me, err := svc.Authenticate(ctx, token); err != nil || me.Username != "alice" {
		t.Fatalf("authenticate: %+v %v", me, err)
	}
	if err := svc.Logout(ctx, token, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, token); !errors.Is(err, admin.ErrNoSession) {
		t.Errorf("after logout: %v", err)
	}
	want := []string{"admin.login", "admin.logout", "admin_user.create"}
	if got := actions(t, log); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("audit = %v", got)
	}
}

func TestWrongCredentialsAndLockout(t *testing.T) {
	svc, env, _ := setup(t)
	ctx := context.Background()
	if _, err := svc.CreateUser(ctx, "cli", "alice", "correct horse battery", admin.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	// Unknown users and wrong passwords give the same error.
	if _, _, err := svc.Login(ctx, "nobody", "correct horse battery", ""); !errors.Is(err, admin.ErrInvalidCredentials) {
		t.Errorf("unknown user: %v", err)
	}
	for i := range admin.DefaultConfig.MaxFailures {
		if _, _, err := svc.Login(ctx, "alice", "wrong password!!", ""); !errors.Is(err, admin.ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	// Locked: even the right password is refused.
	if _, _, err := svc.Login(ctx, "alice", "correct horse battery", ""); !errors.Is(err, admin.ErrLocked) {
		t.Fatalf("locked: %v", err)
	}
	env.Clock.Advance(admin.DefaultConfig.LockoutDuration)
	if _, _, err := svc.Login(ctx, "alice", "correct horse battery", ""); err != nil {
		t.Fatalf("after lockout: %v", err)
	}
	// Success resets the counter: one failure does not lock again.
	if _, _, err := svc.Login(ctx, "alice", "wrong password!!", ""); !errors.Is(err, admin.ErrInvalidCredentials) {
		t.Fatal(err)
	}
	if _, _, err := svc.Login(ctx, "alice", "correct horse battery", ""); err != nil {
		t.Fatalf("counter not reset: %v", err)
	}
}

func TestSessionTimeouts(t *testing.T) {
	svc, env, _ := setup(t)
	ctx := context.Background()
	if _, err := svc.CreateUser(ctx, "cli", "alice", "correct horse battery", admin.RoleViewer); err != nil {
		t.Fatal(err)
	}
	token, _, _ := svc.Login(ctx, "alice", "correct horse battery", "")
	// Activity keeps the session alive past the idle timeout...
	for range 4 {
		env.Clock.Advance(20 * time.Minute)
		if _, err := svc.Authenticate(ctx, token); err != nil {
			t.Fatalf("active session ended: %v", err)
		}
	}
	// ...but idleness ends it.
	env.Clock.Advance(admin.DefaultConfig.IdleTimeout)
	if _, err := svc.Authenticate(ctx, token); !errors.Is(err, admin.ErrNoSession) {
		t.Errorf("idle session: %v", err)
	}
	// The absolute timeout applies however active the session is.
	token, _, _ = svc.Login(ctx, "alice", "correct horse battery", "")
	for elapsed := time.Duration(0); elapsed < admin.DefaultConfig.AbsoluteTimeout-20*time.Minute; elapsed += 20 * time.Minute {
		env.Clock.Advance(20 * time.Minute)
		if _, err := svc.Authenticate(ctx, token); err != nil {
			t.Fatalf("ended early at %v: %v", elapsed, err)
		}
	}
	env.Clock.Advance(40 * time.Minute)
	if _, err := svc.Authenticate(ctx, token); !errors.Is(err, admin.ErrNoSession) {
		t.Errorf("past absolute timeout: %v", err)
	}
	if _, err := svc.Authenticate(ctx, "not-a-token"); !errors.Is(err, admin.ErrNoSession) {
		t.Errorf("garbage token: %v", err)
	}
}

func TestPasswordChangeAndDeleteEndSessions(t *testing.T) {
	svc, _, _ := setup(t)
	ctx := context.Background()
	_, _ = svc.CreateUser(ctx, "cli", "alice", "correct horse battery", admin.RoleAdmin)
	token, _, _ := svc.Login(ctx, "alice", "correct horse battery", "")
	if err := svc.SetPassword(ctx, "cli", "alice", "a brand new passphrase"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, token); !errors.Is(err, admin.ErrNoSession) {
		t.Errorf("session survived password change: %v", err)
	}
	if _, _, err := svc.Login(ctx, "alice", "correct horse battery", ""); !errors.Is(err, admin.ErrInvalidCredentials) {
		t.Errorf("old password accepted: %v", err)
	}
	token, _, err := svc.Login(ctx, "alice", "a brand new passphrase", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteUser(ctx, "cli", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, token); !errors.Is(err, admin.ErrNoSession) {
		t.Errorf("session survived deletion: %v", err)
	}
}

func TestMFA(t *testing.T) {
	svc, env, _ := setup(t)
	ctx := context.Background()
	_, _ = svc.CreateUser(ctx, "cli", "alice", "correct horse battery", admin.RoleAdmin)
	secret, uri, err := svc.EnableMFA(ctx, "cli", "alice", "Tempora")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(uri, "otpauth://totp/Tempora:alice?") || !strings.Contains(uri, "secret="+secret) {
		t.Errorf("uri = %s", uri)
	}
	users, _ := svc.ListUsers(ctx)
	if len(users) != 1 || !users[0].MFAEnabled {
		t.Fatalf("users = %+v", users)
	}
	if _, _, err := svc.Login(ctx, "alice", "correct horse battery", ""); !errors.Is(err, admin.ErrMFARequired) {
		t.Fatalf("no code: %v", err)
	}
	if _, _, err := svc.Login(ctx, "alice", "correct horse battery", "000000"); !errors.Is(err, admin.ErrInvalidCredentials) {
		t.Fatalf("wrong code: %v", err)
	}
	code := admin.TOTPCodeForTest(t, secret, env.Clock.Now())
	if _, _, err := svc.Login(ctx, "alice", "correct horse battery", code); err != nil {
		t.Fatalf("valid code: %v", err)
	}
	// A code works once: replaying it inside its window is refused, and so
	// is the previous step's code (still within the drift allowance).
	if _, _, err := svc.Login(ctx, "alice", "correct horse battery", code); !errors.Is(err, admin.ErrInvalidCredentials) {
		t.Fatalf("replayed code: %v", err)
	}
	env.Clock.Advance(30 * time.Second)
	if _, _, err := svc.Login(ctx, "alice", "correct horse battery", code); !errors.Is(err, admin.ErrInvalidCredentials) {
		t.Fatalf("earlier code after a later login: %v", err)
	}
	code = admin.TOTPCodeForTest(t, secret, env.Clock.Now())
	if _, _, err := svc.Login(ctx, "alice", "correct horse battery", code); err != nil {
		t.Fatalf("next code: %v", err)
	}
	_ = svc.Unlock(ctx, "cli", "alice") // the refused replays counted as failures
	// Wrong password with a valid code is still refused.
	if _, _, err := svc.Login(ctx, "alice", "wrong password!!", code); !errors.Is(err, admin.ErrInvalidCredentials) {
		t.Fatalf("wrong password: %v", err)
	}
	// Without the key, MFA cannot be verified or enabled.
	noKey, _ := admin.New(env.Store, audit.New(env.Store), admin.DefaultConfig, "")
	if _, _, err := noKey.WithClock(env.Clock.Now).Login(ctx, "alice", "correct horse battery", code); !errors.Is(err, admin.ErrNoMFAKey) {
		t.Errorf("no key: %v", err)
	}
	if _, _, err := noKey.EnableMFA(ctx, "cli", "alice", "Tempora"); !errors.Is(err, admin.ErrNoMFAKey) {
		t.Errorf("enable without key: %v", err)
	}
	if err := svc.DisableMFA(ctx, "cli", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Login(ctx, "alice", "correct horse battery", ""); err != nil {
		t.Errorf("after disable: %v", err)
	}
}

func TestShortKeyRejected(t *testing.T) {
	env := apitest.New(t)
	if _, err := admin.New(env.Store, audit.New(env.Store), admin.DefaultConfig, "too-short"); err == nil {
		t.Fatal("short key accepted")
	}
}

// Parallel wrong passwords must not get more guesses than MaxFailures: the
// lock is decided by the same atomic update that counts the failure.
func TestLockoutUnderParallelFailures(t *testing.T) {
	svc, _, _ := setup(t)
	ctx := context.Background()
	if _, err := svc.CreateUser(ctx, "cli", "alice", "correct horse battery", admin.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	const attempts = 12
	start := make(chan struct{})
	errs := make(chan error, attempts)
	for range attempts {
		go func() {
			<-start
			_, _, err := svc.Login(ctx, "alice", "wrong password!!", "")
			errs <- err
		}()
	}
	close(start)
	for range attempts {
		if err := <-errs; !errors.Is(err, admin.ErrInvalidCredentials) && !errors.Is(err, admin.ErrLocked) {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if _, _, err := svc.Login(ctx, "alice", "correct horse battery", ""); !errors.Is(err, admin.ErrLocked) {
		t.Fatalf("after %d parallel failures the account is not locked: %v", attempts, err)
	}
}

// A used code stays used after a restart: the accepted step is stored in
// the database, not in the service (security review L-2 residual).
func TestMFACodeNotReplayableAfterRestart(t *testing.T) {
	svc, env, _ := setup(t)
	ctx := context.Background()
	_, _ = svc.CreateUser(ctx, "cli", "alice", "correct horse battery", admin.RoleAdmin)
	secret, _, err := svc.EnableMFA(ctx, "cli", "alice", "Tempora")
	if err != nil {
		t.Fatal(err)
	}
	code := admin.TOTPCodeForTest(t, secret, env.Clock.Now())
	if _, _, err := svc.Login(ctx, "alice", "correct horse battery", code); err != nil {
		t.Fatalf("valid code: %v", err)
	}

	// A new service over the same database, as after an API restart.
	restarted, err := admin.New(env.Store, audit.New(env.Store), admin.DefaultConfig, key)
	if err != nil {
		t.Fatal(err)
	}
	restarted = restarted.WithClock(env.Clock.Now)
	if _, _, err := restarted.Login(ctx, "alice", "correct horse battery", code); !errors.Is(err, admin.ErrInvalidCredentials) {
		t.Fatalf("code replayed after restart: %v", err)
	}
	env.Clock.Advance(30 * time.Second)
	next := admin.TOTPCodeForTest(t, secret, env.Clock.Now())
	if _, _, err := restarted.Login(ctx, "alice", "correct horse battery", next); err != nil {
		t.Fatalf("next code after restart: %v", err)
	}

	// A new secret starts afresh: the stored step is reset, so its code for
	// the current step is accepted.
	secret, _, err = svc.EnableMFA(ctx, "cli", "alice", "Tempora")
	if err != nil {
		t.Fatal(err)
	}
	fresh := admin.TOTPCodeForTest(t, secret, env.Clock.Now())
	if _, _, err := restarted.Login(ctx, "alice", "correct horse battery", fresh); err != nil {
		t.Fatalf("first code of a new secret: %v", err)
	}
}

// Parallel sign-ins with the same valid code: exactly one succeeds.
func TestMFACodeSingleUseUnderParallelLogins(t *testing.T) {
	svc, env, _ := setup(t)
	ctx := context.Background()
	_, _ = svc.CreateUser(ctx, "cli", "alice", "correct horse battery", admin.RoleAdmin)
	secret, _, err := svc.EnableMFA(ctx, "cli", "alice", "Tempora")
	if err != nil {
		t.Fatal(err)
	}
	code := admin.TOTPCodeForTest(t, secret, env.Clock.Now())
	const attempts = 4 // below MaxFailures, so the refusals cannot lock the account
	start := make(chan struct{})
	errs := make(chan error, attempts)
	for range attempts {
		go func() {
			<-start
			_, _, err := svc.Login(ctx, "alice", "correct horse battery", code)
			errs <- err
		}()
	}
	close(start)
	succeeded := 0
	for range attempts {
		err := <-errs
		switch {
		case err == nil:
			succeeded++
		case !errors.Is(err, admin.ErrInvalidCredentials):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("%d parallel sign-ins succeeded with one code, want 1", succeeded)
	}
}

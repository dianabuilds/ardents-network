package runtime

import (
	"context"
	"errors"
	"runtime"
	"time"
)

// A timeout reports unavailability but cannot make the original Node or State
// appear joined. The final result is retained until physical completion.
func awaitNodeCompletion(joined <-chan InvocationCompletion, timeout <-chan time.Time, notify func(context.Context)) (InvocationCompletion, bool) {
	select {
	case result := <-joined:
		return result, false
	case <-timeout:
		noticeContext, cancel := context.WithCancel(context.Background())
		noticeDone := make(chan struct{})
		go func() { defer close(noticeDone); notify(noticeContext) }()
		result := <-joined
		<-noticeDone
		cancel()
		return result, true
	}
}

// InvocationRole is the termination contract of an already running Node role.
type InvocationRole interface {
	Stop()
	// Retirement returns the serving context and the time admission was first denied.
	// The time is zero while admission is open.
	Retirement() (context.Context, time.Time)
	Close() error
	JoinedOutcome() string
	JoinedFailureOwners() (string, string)
}

// RuntimeInvocation is the original process handle with its first failure report.
type RuntimeInvocation interface {
	InvocationRole
	Done() <-chan struct{}
	FirstFailure() *FailureDiagnostic
}

// RuntimeAvailable reports whether the selected host can start a Node role.
const RuntimeAvailable = runtime.GOOS == "linux"

// InvocationCompletion describes the physically joined invocation. The original
// authority is retained until the role has joined, including after a timeout.
type InvocationCompletion struct {
	Outcome               string
	FirstOwner            string
	CleanupOwner          string
	AuthorityReleaseError error
	AnnouncementError     error
	TimedOut              bool
}

// SuperviseInvocation announces a running role, waits for cancellation or role
// retirement, and joins it before releasing its borrowed authority. The timeout
// callback reports slow retirement without releasing the authority early.
func SuperviseInvocation(ctx context.Context, original InvocationRole, wait time.Duration, announce func(context.Context) error, unavailable func(context.Context), releaseAuthority func() error) InvocationCompletion {
	serving, _ := original.Retirement()
	announcement, cancelAnnouncement := context.WithCancel(serving)
	failed := make(chan struct{})
	completion := make(chan InvocationCompletion, 1)
	go func() {
		select {
		case <-ctx.Done():
		case <-serving.Done():
		case <-failed:
		}
		cancelAnnouncement()
		completion <- awaitInvocationRetirement(original, wait, unavailable, releaseAuthority)
	}()

	err := announce(announcement)
	if err == context.Canceled && announcement.Err() == context.Canceled && ctx.Err() != context.DeadlineExceeded {
		err = nil
	}
	if err != nil {
		close(failed)
	}
	result := <-completion
	result.AnnouncementError = err
	return result
}

func awaitInvocationRetirement(original InvocationRole, wait time.Duration, unavailable func(context.Context), releaseAuthority func() error) InvocationCompletion {
	_, started := original.Retirement()
	if !started.IsZero() {
		wait = time.Until(started.Add(wait))
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	joined := make(chan InvocationCompletion, 1)
	go func() {
		original.Stop()
		_ = original.Close()
		first, cleanup := original.JoinedFailureOwners()
		joined <- InvocationCompletion{
			Outcome: original.JoinedOutcome(), FirstOwner: first, CleanupOwner: cleanup,
			AuthorityReleaseError: releaseAuthority(),
		}
	}()
	result, timedOut := awaitNodeCompletion(joined, timer.C, unavailable)
	result.TimedOut = timedOut
	return result
}

// Route's watcher can observe this invocation's own already-denied admission
// while SIGINT cleanup is joining. Only that exact unwrapped local notice is
// not a cleanup failure. Foreign causes and single-error physical wrappers are
// retained, even if they wrap cancellation or this notice. This does not infer
// successful physical completion: Receiver.Close has already joined its users.
func originalRetirementResult(result, notice error) error {
	retained, _ := removeOriginalRetirementNotice(result, notice)
	return retained
}

// Preserve every unchanged error node: another owner may subsequently remove
// its exact retained operational subtree while keeping physical wrappers.
func removeOriginalRetirementNotice(result, notice error) (error, bool) {
	if result == notice {
		return nil, result != nil
	}
	if joined, ok := result.(interface{ Unwrap() []error }); ok {
		var retained []error
		changed := false
		for _, cause := range joined.Unwrap() {
			next, removed := removeOriginalRetirementNotice(cause, notice)
			retained = append(retained, next)
			changed = changed || removed
		}
		if changed {
			return errors.Join(retained...), true
		}
	}
	return result, false
}

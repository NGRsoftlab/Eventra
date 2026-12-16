package runtime

import (
	"errors"
	"strings"
	"testing"

	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/genapi"
)

func TestSendOneErrorPassesSuccessThrough(t *testing.T) {
	if err := sendOneError(nil); err != nil {
		t.Fatalf("sendOneError(nil) = %v, want nil", err)
	}
}

func TestSendOneErrorMapsUnknownSourceToNotFound(t *testing.T) {
	err := sendOneError(genapi.ErrSourceNotFound)
	if !errors.Is(err, domainloadjob.ErrSourceNotFound) {
		t.Fatalf("sendOneError() = %v, want domain ErrSourceNotFound", err)
	}
	if domain.KindOf(err) != domain.KindNotFound {
		t.Fatalf("kind = %q, want %q", domain.KindOf(err), domain.KindNotFound)
	}
}

func TestSendOneErrorMapsConfigErrorToInvalid(t *testing.T) {
	cause := errors.New("template is required")
	err := sendOneError(&genapi.ConfigError{Err: cause})
	if domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("kind = %q, want %q", domain.KindOf(err), domain.KindInvalid)
	}
	if !strings.Contains(err.Error(), cause.Error()) {
		t.Fatalf("error = %q, want it to carry %q", err.Error(), cause.Error())
	}
}

func TestSendOneErrorMapsConnectFailureToUpstream(t *testing.T) {
	cause := errors.New("dial failed")
	err := sendOneError(&genapi.SendError{Stage: genapi.SendStageConnect, Err: cause})
	if domain.KindOf(err) != domain.KindUpstream {
		t.Fatalf("kind = %q, want %q", domain.KindOf(err), domain.KindUpstream)
	}
	if !strings.Contains(err.Error(), "не удалось подключиться к ресиверу") {
		t.Fatalf("error = %q, want the connect message", err.Error())
	}
	if !strings.Contains(err.Error(), cause.Error()) {
		t.Fatalf("error = %q, want it to carry %q", err.Error(), cause.Error())
	}
}

func TestSendOneErrorMapsDeliverFailureToUpstream(t *testing.T) {
	cause := errors.New("write failed")
	err := sendOneError(&genapi.SendError{Stage: genapi.SendStageDeliver, Err: cause})
	if domain.KindOf(err) != domain.KindUpstream {
		t.Fatalf("kind = %q, want %q", domain.KindOf(err), domain.KindUpstream)
	}
	if !strings.Contains(err.Error(), "не удалось отправить событие") {
		t.Fatalf("error = %q, want the deliver message", err.Error())
	}
}

func TestSendOneErrorFallsBackToInternal(t *testing.T) {
	err := sendOneError(errors.New("something else"))
	if domain.KindOf(err) != domain.KindInternal {
		t.Fatalf("kind = %q, want %q", domain.KindOf(err), domain.KindInternal)
	}
}

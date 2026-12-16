package loadjob

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"epsgen/internal/domain"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/executor"
)

func TestSendOneResolvesTemplateBeforeSending(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = conn.Close() }()
	host, rawPort, err := net.SplitHostPort(conn.LocalAddr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil {
		t.Fatalf("port: %v", err)
	}

	catalog := fakeCatalog{"demo-tpl": domaintemplate.Template{Name: "demo-tpl", Group: "demo", Body: "resolved body"}}
	service, _, _ := newService(t, catalog)
	cfg := executor.Config{
		Name: "demo",
		Sources: []executor.SourceConfig{{
			Name:       "demo",
			Type:       "syslog",
			Receiver:   executor.ReceiverConfig{Host: host, Port: port, Transport: "udp"},
			Generation: executor.GenerationConfig{EPS: 1, Template: executor.TemplateConfig{Name: "demo-tpl"}},
		}},
	}

	if err := service.SendOne(context.Background(), cfg, 0, 0); err != nil {
		t.Fatalf("SendOne() error = %v", err)
	}

	buffer := make([]byte, 4096)
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("deadline: %v", err)
	}
	read, _, err := conn.ReadFrom(buffer)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got := strings.TrimSpace(string(buffer[:read])); got != "resolved body" {
		t.Fatalf("payload = %q, want %q", got, "resolved body")
	}
}

func TestSendOneRejectsUnknownTemplate(t *testing.T) {
	service, _, _ := newService(t, fakeCatalog{})
	cfg := executor.Config{
		Sources: []executor.SourceConfig{{
			Type:       "syslog",
			Receiver:   executor.ReceiverConfig{Host: "127.0.0.1", Port: 514, Transport: "udp"},
			Generation: executor.GenerationConfig{EPS: 1, Template: executor.TemplateConfig{Name: "missing"}},
		}},
	}

	err := service.SendOne(context.Background(), cfg, 0, 0)
	if domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("SendOne() error = %v, want invalid", err)
	}
}

func TestSendBatchResolvesTemplateOnce(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = conn.Close() }()
	host, rawPort, err := net.SplitHostPort(conn.LocalAddr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil {
		t.Fatalf("port: %v", err)
	}

	catalog := fakeCatalog{"demo-tpl": domaintemplate.Template{Name: "demo-tpl", Group: "demo", Body: "resolved body"}}
	service, _, _ := newService(t, catalog)
	cfg := executor.Config{
		Name: "demo",
		Sources: []executor.SourceConfig{{
			Name:       "demo",
			Type:       "syslog",
			Receiver:   executor.ReceiverConfig{Host: host, Port: port, Transport: "udp"},
			Generation: executor.GenerationConfig{EPS: 1, Template: executor.TemplateConfig{Name: "demo-tpl"}},
		}},
	}

	sent, err := service.SendBatch(context.Background(), cfg, 0, 2, 0)
	if err != nil {
		t.Fatalf("SendBatch() error = %v", err)
	}
	if sent != 2 {
		t.Fatalf("sent = %d, want 2", sent)
	}

	buffer := make([]byte, 4096)
	for index := 0; index < 2; index++ {
		if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatalf("deadline: %v", err)
		}
		read, _, err := conn.ReadFrom(buffer)
		if err != nil {
			t.Fatalf("read %d: %v", index, err)
		}
		if got := strings.TrimSpace(string(buffer[:read])); got != "resolved body" {
			t.Fatalf("payload %d = %q, want %q", index, got, "resolved body")
		}
	}
}

func TestSendBatchRejectsCountAboveTheCap(t *testing.T) {
	service, _, _ := newService(t, fakeCatalog{})
	cfg := executor.Config{
		Name: "demo",
		Sources: []executor.SourceConfig{{
			Name:       "demo",
			Type:       "syslog",
			Receiver:   executor.ReceiverConfig{Host: "127.0.0.1", Port: 514, Transport: "udp"},
			Generation: executor.GenerationConfig{EPS: 1, Template: executor.TemplateConfig{Body: "body"}},
		}},
	}

	_, err := service.SendBatch(context.Background(), cfg, 0, executor.MaxSendBatch+1, 0)
	if domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("SendBatch() error = %v, want invalid", err)
	}
}

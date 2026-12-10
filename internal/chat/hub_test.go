package chat

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func startTestHub(t *testing.T, root string) (*Hub, *recorder) {
	t.Helper()
	rec := &recorder{}
	h := NewHub(HubConfig{
		Connect:      LocalConnector(root),
		PollInterval: 20 * time.Millisecond,
		OnMessages:   rec.add,
	})
	h.Start(context.Background())
	t.Cleanup(h.Stop)
	waitFor(t, func() bool { return h.Status().State == "online" })
	return h, rec
}

type recorder struct {
	mu   sync.Mutex
	msgs []Message
}

func (r *recorder) add(m []Message) {
	r.mu.Lock()
	r.msgs = append(r.msgs, m...)
	r.mu.Unlock()
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.msgs)
}

// Запас с учётом опроса hub раз в 2 с и медленных раннеров под -race.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timeout waiting for condition")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHubLayoutAndHelper(t *testing.T) {
	root := t.TempDir()
	startTestHub(t, root)
	helper, err := os.ReadFile(filepath.Join(root, RootDirName, HelperName))
	if err != nil {
		t.Fatal(err)
	}
	if string(helper) != string(HelperScript()) {
		t.Fatal("helper differs from embedded script")
	}
	for _, d := range []string{"messages", "files"} {
		if st, err := os.Stat(filepath.Join(root, RootDirName, d)); err != nil || !st.IsDir() {
			t.Fatalf("%s not created: %v", d, err)
		}
	}
}

func TestHubSendSeenByOtherHub(t *testing.T) {
	root := t.TempDir()
	a, _ := startTestHub(t, root)
	b, recB := startTestHub(t, root)

	sent, err := a.Send(Message{From: "Max", Kind: KindHuman, Machine: "a", Text: "привет"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return recB.count() == 1 })
	got := b.Messages("", 0)
	if len(got) != 1 || got[0] != sent {
		t.Fatalf("b got %+v, want %+v", got, sent)
	}

	// Повторный опрос не дублирует сообщение.
	time.Sleep(100 * time.Millisecond)
	if recB.count() != 1 {
		t.Fatalf("duplicate delivery: %d", recB.count())
	}
}

func TestHubWait(t *testing.T) {
	root := t.TempDir()
	a, _ := startTestHub(t, root)
	b, _ := startTestHub(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan []Message, 1)
	go func() { done <- b.Wait(ctx, b.Latest()) }()
	time.Sleep(50 * time.Millisecond)
	if _, err := a.Send(Message{From: "bot", Kind: KindAI, Text: "готово"}); err != nil {
		t.Fatal(err)
	}
	msgs := <-done
	if len(msgs) != 1 || msgs[0].Text != "готово" || msgs[0].Kind != KindAI {
		t.Fatalf("wait got %+v", msgs)
	}

	short, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel2()
	if got := b.Wait(short, b.Latest()); got != nil {
		t.Fatalf("expected timeout, got %+v", got)
	}
}

func TestHubFileRoundTrip(t *testing.T) {
	root := t.TempDir()
	a, _ := startTestHub(t, root)
	b, recB := startTestHub(t, root)

	src := filepath.Join(t.TempDir(), "data.bin")
	payload := []byte("file payload")
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	var last Progress
	m, err := a.SendFile(context.Background(), Message{From: "Max", Kind: KindHuman, Text: "лови"}, src, func(p Progress) { last = p })
	if err != nil {
		t.Fatal(err)
	}
	if !last.Done || last.Error != "" || m.File != "data.bin" || m.Size != int64(len(payload)) {
		t.Fatalf("upload: %+v %+v", m, last)
	}

	waitFor(t, func() bool { return recB.count() == 1 })
	dst := filepath.Join(t.TempDir(), "out.bin")
	if err := b.Download(context.Background(), m.ID, dst, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("download got %q %v", got, err)
	}
}

func TestHubSendOffline(t *testing.T) {
	h := NewHub(HubConfig{Connect: LocalConnector(t.TempDir())})
	if _, err := h.Send(Message{From: "x", Kind: KindHuman, Text: "y"}); err != ErrOffline {
		t.Fatalf("expected ErrOffline, got %v", err)
	}
}

// Ошибку, которую повтор не исправит (отказ в ключе), hub не повторяет:
// частые повторы fail2ban считает перебором.
func TestHubStopsOnPermanentError(t *testing.T) {
	var calls atomic.Int32
	h := NewHub(HubConfig{
		Connect: func(context.Context) (Conn, error) {
			calls.Add(1)
			return nil, errors.New("ssh: unable to authenticate")
		},
		PermanentError: func(err error) string { return "остановлено: " + err.Error() },
	})
	h.Start(context.Background())
	t.Cleanup(h.Stop)
	waitFor(t, func() bool { return h.Status().State == "error" })
	time.Sleep(2500 * time.Millisecond) // больше первого backoff (2 с)
	if n := calls.Load(); n != 1 {
		t.Fatalf("connect called %d times, want 1", n)
	}
	if st := h.Status(); st.Error != "остановлено: ssh: unable to authenticate" {
		t.Fatalf("status = %+v", st)
	}
}

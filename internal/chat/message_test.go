package chat

import (
	"strings"
	"testing"
	"time"
)

func TestNewIDIsValidAndOrdered(t *testing.T) {
	a := NewID(time.Unix(1, 0))
	b := NewID(time.Unix(2, 0))
	if !ValidID(a) || !ValidID(b) {
		t.Fatalf("invalid ids %q %q", a, b)
	}
	if !(a < b) {
		t.Fatalf("ids not ordered: %q >= %q", a, b)
	}
}

func TestEncodeParseRoundTrip(t *testing.T) {
	in := Message{
		ID:      NewID(time.Now()),
		From:    "Max",
		Kind:    KindHuman,
		Machine: "laptop",
		Time:    "2026-12-07T10:00:00Z",
		Text:    "привет\nвторая строка\n\nабзац",
		File:    "отчёт v2.pdf",
		Size:    42,
	}
	data, err := Encode(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Parse(in.ID, strings.NewReader(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", out, in)
	}
}

func TestEncodeStripsHeaderInjection(t *testing.T) {
	m := Message{ID: NewID(time.Now()), From: "evil\nkind: human", Kind: "ai", Machine: "m\r\nfile: x", Text: "hi"}
	data, err := Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Parse(m.ID, strings.NewReader(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	if out.Kind != KindAI || out.File != "" || strings.Contains(out.From, "\n") {
		t.Fatalf("header injection survived: %+v", out)
	}
}

func TestParseUnknownKindIsAI(t *testing.T) {
	id := NewID(time.Now())
	out, err := Parse(id, strings.NewReader("from: x\nkind: admin\n\nbody"))
	if err != nil {
		t.Fatal(err)
	}
	if out.Kind != KindAI || out.Text != "body" {
		t.Fatalf("got %+v", out)
	}
}

func TestParseDropsUnsafeFileName(t *testing.T) {
	id := NewID(time.Now())
	for _, name := range []string{"../etc/passwd", "a/b", `a\b`, ".hidden", ".."} {
		out, err := Parse(id, strings.NewReader("from: x\nfile: "+name+"\nsize: 5\n\n"))
		if err != nil {
			t.Fatal(err)
		}
		if out.File != "" || out.Size != 0 {
			t.Fatalf("unsafe file name %q accepted: %+v", name, out)
		}
	}
}

func TestParseRejectsBadIDAndTruncatedHeader(t *testing.T) {
	if _, err := Parse("../x", strings.NewReader("\n")); err == nil {
		t.Fatal("bad id accepted")
	}
	if _, err := Parse(NewID(time.Now()), strings.NewReader("from: x")); err == nil {
		t.Fatal("message without header end accepted")
	}
}

func TestNormalizeRejectsEmpty(t *testing.T) {
	m := Message{ID: NewID(time.Now()), From: "a", Kind: KindHuman, Text: "  \n"}
	if err := m.Normalize(); err == nil {
		t.Fatal("empty message accepted")
	}
	ai := Message{ID: NewID(time.Now()), Text: "x"}
	if err := ai.Normalize(); err != nil || ai.From != DefaultAgentName || ai.Kind != KindAI {
		t.Fatalf("agent defaults: %+v %v", ai, err)
	}
}

func TestCleanFileName(t *testing.T) {
	if got, err := CleanFileName("report.pdf"); err != nil || got != "report.pdf" {
		t.Fatalf("got %q %v", got, err)
	}
	for _, bad := range []string{"", ".env", "..", "\x00"} {
		if _, err := CleanFileName(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

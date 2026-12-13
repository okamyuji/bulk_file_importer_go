package railscookie

import (
	"strings"
	"testing"
)

func TestSealRoundTrip(t *testing.T) {
	s := New("not-a-real-key", "_app_session")
	sealed, err := s.Seal([]byte(`{"a":"é&"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(sealed, "+/= ;") {
		t.Errorf("sealed value is not cookie safe: %s", sealed)
	}
	got, err := s.Open(sealed)
	if err != nil || string(got) != `{"a":"é&"}` {
		t.Fatalf("Open = %q, %v", got, err)
	}
}

// Rails 8.1のActionDispatchが発行した値。鍵は平文の"not-a-real-key"。
func TestOpenReadsRailsCookie(t *testing.T) {
	got, err := New("not-a-real-key", "_app_session").Open(railsSealed)
	if err != nil || string(got) != `{"session_id":"abc"}` {
		t.Fatalf("Open = %q, %v", got, err)
	}
}

func TestOpenRejects(t *testing.T) {
	s := New("not-a-real-key", "_app_session")
	sealed, _ := s.Seal([]byte("x"))
	other, _ := New("not-a-real-key", "_other").Seal([]byte("x"))
	for name, v := range map[string]string{
		"empty": "", "parts": "a--b", "base64": "!--!--!", "short iv": "YQ==--YQ==--YQ==",
		"tampered": "A" + sealed, "wrong purpose": other,
	} {
		if got, err := s.Open(v); err == nil {
			t.Errorf("%s: Open = %q, want error", name, got)
		}
	}
}

const railsSealed = "N%2F2CucuNrfSvUQAOo%2FhoksxO3ztjZv%2BEjWNXm2XXjGXGD1xCnnbuxebwymPL7Qpv%2FOuf1olWO9dTvG9ESwT2KLllUTruTvBzlu06ch4gqCbNXZqFjPv1WA1HyFA%3D--uudlweoC3g6IyDoy--BjNGZse6iUEMJs5K7Oqd0w%3D%3D"

// Tests for the speech client, against a pretend speech service: a clip
// sent as the service reads one, its words returned, and its refusals.

package speech

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// heard is what the pretend service was sent with a clip.
type heard struct {
	path, model, file, clip, language string
}

// pretendService answers a clip sent with the key k with the words text,
// keeping what it was sent in got, and 401 to any other key, naming the
// key as the real service does.
func pretendService(t *testing.T, k, text string, got *heard) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "); key != k {
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "Incorrect API key provided: " + key + ".\nSee the docs."}})
			return
		}
		f, h, err := r.FormFile("file")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(f)
		*got = heard{path: r.URL.Path, model: r.FormValue("model"), file: h.Filename, clip: string(b), language: r.FormValue("language")}
		json.NewEncoder(w).Encode(map[string]string{"text": text})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestAClipsWordsAreReturned checks Text: the clip goes to the service as
// a file named for its kind, which is how the service tells its format,
// with the model and the key, and the words come back without the spaces
// around them.
func TestAClipsWordsAreReturned(t *testing.T) {
	for _, c := range []struct{ kind, file string }{
		{"audio/webm", "clip.webm"},
		{"audio/webm;codecs=opus", "clip.webm"},
		{"audio/mp4", "clip.mp4"},
		{"audio/ogg; codecs=opus", "clip.ogg"},
		{"audio/wav", "clip.wav"},
	} {
		var got heard
		srv := pretendService(t, "sp-k3y", " Put the legend on the right.\n", &got)
		text, err := New(srv.URL, "sp-k3y").Text(t.Context(), []byte("the sound"), c.kind, "")
		if err != nil || text != "Put the legend on the right." {
			t.Errorf("%s: %q, %v", c.kind, text, err)
		}
		if want := (heard{"/v1/audio/transcriptions", "gpt-4o-mini-transcribe", c.file, "the sound", ""}); got != want {
			t.Errorf("%s: the service was sent %+v, want %+v", c.kind, got, want)
		}
	}
}

// TestTheLanguageSpokenIsToldToTheService checks Text given a language:
// the service is told it, so English with an accent is not written down
// as another language's words.
func TestTheLanguageSpokenIsToldToTheService(t *testing.T) {
	var got heard
	srv := pretendService(t, "sp-k3y", "Open Chrome.", &got)
	if _, err := New(srv.URL, "sp-k3y").Text(t.Context(), []byte("the sound"), "audio/wav", "en"); err != nil || got.language != "en" {
		t.Errorf("the service was told the language %q, %v, want en", got.language, err)
	}
}

// TestARefusalSaysWhyWithoutTheKey checks a clip the service refuses: the
// error gives the service's status and the first line of its reason, with
// the key hidden where the service repeats it.
func TestARefusalSaysWhyWithoutTheKey(t *testing.T) {
	var got heard
	srv := pretendService(t, "sp-k3y", "", &got)
	_, err := New(srv.URL, "old-k3y").Text(t.Context(), []byte("the sound"), "audio/webm", "")
	want := "turn the clip into text: the answer was 401 Unauthorized: Incorrect API key provided: ⟪the speech key⟫."
	if err == nil || err.Error() != want {
		t.Errorf("got %v, want %s", err, want)
	}
}

// TestAKindTheServiceCannotReadIsRefused checks a clip that is no sound
// the service reads: ErrKind, and nothing is sent.
func TestAKindTheServiceCannotReadIsRefused(t *testing.T) {
	var got heard
	srv := pretendService(t, "sp-k3y", "words", &got)
	for _, kind := range []string{"", "text/plain", "audio/", "audio/webm; codecs"} {
		if _, err := New(srv.URL, "sp-k3y").Text(t.Context(), []byte("the sound"), kind, ""); !errors.Is(err, ErrKind) {
			t.Errorf("%q: %v", kind, err)
		}
	}
	if got != (heard{}) {
		t.Errorf("the service was sent %+v", got)
	}
}

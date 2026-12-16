// The speech client: a clip of someone speaking, turned into its words.

// Package speech is the only package that calls the speech service: it
// sends a clip of someone speaking and returns the words as text. The
// Console uses it for the microphone in a chat's message box.
package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// model is the service's model that reads a clip: its quick one, which
	// answers a spoken sentence in about a second.
	model = "gpt-4o-mini-transcribe"
	// maxAnswer is the most of an answer read: the words of a clip are
	// never this long.
	maxAnswer = 1 << 20
	// maxReason is the most of the service's reason for an error kept, in
	// bytes.
	maxReason = 200
)

// ErrKind is the error of a clip whose media type is not a sound the
// service reads.
var ErrKind = errors.New("not a sound the speech service reads: want audio/webm, audio/mp4, audio/ogg or audio/wav")

// files names the file a clip of each media type is sent as. The service
// tells a clip's format by its file's name, not by its media type.
var files = map[string]string{
	"audio/webm": "clip.webm",
	"audio/mp4":  "clip.mp4",
	"audio/ogg":  "clip.ogg",
	"audio/wav":  "clip.wav",
}

// Client calls the speech service with an account's key.
type Client struct {
	address, key string
	http         *http.Client
}

// New returns a client of the speech service at address, which the
// Console gives as its OpenAI address, with the account's key. A clip is
// a sentence or two, so a call gives up after a minute. It follows no redirect: one would take the clip, and
// with it what the person said, to another address.
func New(address, key string) *Client {
	return &Client{address: strings.TrimSuffix(address, "/"), key: key, http: &http.Client{Timeout: time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Text returns the words spoken in clip, a recording of the media type
// kind, such as "audio/webm" or, as a browser names what it recorded,
// "audio/webm;codecs=opus". A clip in which nothing is said gives "".
//
// language is the language spoken, as its two or three letters ("en"), or
// "" for the service to tell. Told the language, the service does not
// write English spoken with an accent as another language's words.
func (c *Client) Text(ctx context.Context, clip []byte, kind, language string) (string, error) {
	base, _, err := mime.ParseMediaType(kind)
	file, ok := files[base]
	if err != nil || !ok {
		return "", ErrKind
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	form.WriteField("model", model)
	if language != "" {
		form.WriteField("language", language)
	}
	part, _ := form.CreateFormFile("file", file)
	part.Write(clip)
	form.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.address+"/v1/audio/transcriptions", &body)
	if err != nil {
		return "", fmt.Errorf("turn the clip into text: %w", err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+c.key)
	var out struct {
		Text string `json:"text"`
	}
	if err := c.do(req, &out); err != nil {
		return "", c.fail(err)
	}
	return strings.TrimSpace(out.Text), nil
}

// fail is the error of a clip not turned into text, with the key hidden
// where the service repeats it, as it does for a key it refuses.
func (c *Client) fail(err error) error {
	if text := err.Error(); c.key != "" && strings.Contains(text, c.key) {
		return fmt.Errorf("turn the clip into text: %s", strings.ReplaceAll(text, c.key, "⟪the speech key⟫"))
	}
	return fmt.Errorf("turn the clip into text: %w", err)
}

// do sends req and reads a good answer into out, or says why there is
// none: the service not reached, an answer too big, or its status and
// reason.
func (c *Client) do(req *http.Request, out any) error {
	res, err := c.http.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return fmt.Errorf("reach the speech service: %w", err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	switch {
	case err != nil:
		return fmt.Errorf("read the speech service's answer: %w", err)
	case len(b) > maxAnswer:
		return fmt.Errorf("the answer is over %d MiB", maxAnswer>>20)
	case res.StatusCode != http.StatusOK && reason(b) == "":
		return fmt.Errorf("the answer was %s", res.Status)
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("the answer was %s: %s", res.Status, reason(b))
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("read the speech service's answer: %w", err)
	}
	return nil
}

// reason is the service's reason for an error answer: the first line of
// its message, at most maxReason bytes, or "" when it gave none.
func reason(b []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(b, &e) != nil {
		return ""
	}
	why, _, _ := strings.Cut(strings.TrimSpace(e.Error.Message), "\n")
	for len(why) > maxReason {
		_, n := utf8.DecodeLastRuneInString(why)
		why = why[:len(why)-n]
	}
	return why
}

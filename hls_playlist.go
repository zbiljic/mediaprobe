package mediaprobe

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
	"net/http/cookiejar"
)

// maxRewrittenPlaylistSize bounds the playlist bytes held in memory for a
// rewrite. A larger body passes through unchanged.
const maxRewrittenPlaylistSize = 4 << 20

var (
	hlsPlaylistHeader = []byte("#EXTM3U")
	hlsStartTag       = []byte("#EXT-X-START:")
)

// hlsHTTPClient returns a copy of client whose transport drops EXT-X-START
// tags from playlists. The HLS client rejects a tag whose TIME-OFFSET is zero,
// which the HLS specification allows and live services send, and it never
// uses the start offset. A nil client gets the HLS client's defaults.
func hlsHTTPClient(client *http.Client) *http.Client {
	var copied http.Client
	if client != nil {
		copied = *client
	} else {
		jar, _ := cookiejar.New(nil)
		copied.Jar = jar
	}
	next := copied.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	copied.Transport = hlsPlaylistTransport{next: next}
	return &copied
}

type hlsPlaylistTransport struct {
	next http.RoundTripper
}

func (t hlsPlaylistTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := t.next.RoundTrip(request)
	if err != nil || response.StatusCode != http.StatusOK || response.Body == nil {
		return response, err
	}

	body := bufio.NewReader(response.Body)
	head, _ := body.Peek(len(hlsPlaylistHeader))
	if !bytes.Equal(head, hlsPlaylistHeader) {
		response.Body = bufferedBody{Reader: body, Closer: response.Body}
		return response, nil
	}

	playlist, err := io.ReadAll(io.LimitReader(body, maxRewrittenPlaylistSize+1))
	if err != nil {
		_ = response.Body.Close()
		return nil, err
	}
	if len(playlist) > maxRewrittenPlaylistSize {
		response.Body = bufferedBody{
			Reader: io.MultiReader(bytes.NewReader(playlist), body),
			Closer: response.Body,
		}
		return response, nil
	}
	_ = response.Body.Close()

	playlist = dropHLSStartTags(playlist)
	response.Body = io.NopCloser(bytes.NewReader(playlist))
	response.ContentLength = int64(len(playlist))
	response.Header.Del("Content-Length")
	return response, nil
}

func dropHLSStartTags(playlist []byte) []byte {
	if !bytes.Contains(playlist, hlsStartTag) {
		return playlist
	}

	lines := bytes.SplitAfter(playlist, []byte("\n"))
	kept := lines[:0]
	for _, line := range lines {
		if !bytes.HasPrefix(line, hlsStartTag) {
			kept = append(kept, line)
		}
	}
	return bytes.Join(kept, nil)
}

type bufferedBody struct {
	io.Reader
	io.Closer
}

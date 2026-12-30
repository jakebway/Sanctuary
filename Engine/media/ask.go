package media

import (
	"bytes"
	"context"
	"net/http"
	"strings"
)

// ownerKey marks questions from the app itself. Nothing that arrives over the network can carry it.
type ownerKey struct{}

func isOwner(r *http.Request) bool { return r.Context().Value(ownerKey{}) != nil }

type answer struct {
	head http.Header
	code int
	body bytes.Buffer
}

func (a *answer) Header() http.Header { return a.head }
func (a *answer) WriteHeader(code int) {
	if a.code == 0 {
		a.code = code
	}
}
func (a *answer) Write(p []byte) (int, error) {
	a.WriteHeader(http.StatusOK)
	return a.body.Write(p)
}

// Ask lets the app use what the website uses, without a password: captions, choices, watch positions.
func (s *Server) Ask(method, path, body string) (code int, text string) {
	r, err := http.NewRequestWithContext(context.WithValue(context.Background(), ownerKey{}, true), method, path, strings.NewReader(body))
	if err != nil {
		return http.StatusBadRequest, "Bad request"
	}
	a := &answer{head: http.Header{}}
	s.mux.ServeHTTP(a, r)
	a.WriteHeader(http.StatusOK)
	return a.code, a.body.String()
}

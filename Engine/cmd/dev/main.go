// Runs just the website on a computer, for trying changes: go run ./cmd/dev FOLDER PASSWORD
package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"

	"sanctuary/media"
)

func main() {
	state, _ := os.MkdirTemp("", "sanctuary")
	s := media.New(media.Config{MediaDir: os.Args[1], ArtDir: state, SmallDir: state, StateDir: state, Password: os.Args[2], Secret: "dev"})
	if stand := os.Getenv("FINDER"); stand != "" { // a stand-in for the online services
		s.Finder.Titles, s.Finder.Captions, s.Finder.Hosts = stand, stand, []string{"127.0.0.1"}
	}
	s.Ear = func(path string, start, length float64, hear func([]int16)) bool { // needs ffmpeg
		raw, err := exec.Command("ffmpeg", "-v", "error", "-ss", fmt.Sprint(start), "-t", fmt.Sprint(length), "-i", path, "-vn", "-ac", "1", "-ar", "8000", "-f", "s16le", "-").Output()
		samples := make([]int16, len(raw)/2)
		for i := range samples {
			samples[i] = int16(raw[2*i]) | int16(raw[2*i+1])<<8
		}
		hear(samples)
		return err == nil
	}
	h := s.HTTPServer(func(c net.Conn) string { h, _, _ := net.SplitHostPort(c.RemoteAddr().String()); return h })
	h.Addr = "127.0.0.1:8765"
	fmt.Println("http://" + h.Addr)
	if err := h.ListenAndServe(); err != http.ErrServerClosed {
		fmt.Println(err)
	}
}

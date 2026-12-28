package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"text/template"
)

func mp4Box(kind string, payload []byte) []byte {
	box := binary.BigEndian.AppendUint32(nil, uint32(8+len(payload)))
	return append(append(box, kind...), payload...)
}

// syntheticMotionPhoto writes a minimal motion photo, so these tests need no sample file.
func syntheticMotionPhoto(t *testing.T) (path string, stillSize, videoSize int64) {
	t.Helper()
	video := append(mp4Box("ftyp", []byte("isom\x00\x00\x00\x00")), mp4Box("mdat", bytes.Repeat([]byte{7}, 4096))...)
	xmp := append([]byte{}, xmpStandardID...)
	xmp = fmt.Appendf(xmp, `<x GCamera:MotionPhoto="1"><Container:Item Item:Semantic="Primary" Item:Length="0"/>`+
		`<Container:Item Item:Semantic="MotionPhoto" Item:Length="%d"/></x>`, len(video))
	still := append([]byte{}, 0xFF, 0xD8, 0xFF, 0xE1)
	still = binary.BigEndian.AppendUint16(still, uint16(len(xmp)+2))
	still = append(still, xmp...)
	still = append(still, 0xFF, 0xDA, 0x00, 0x02, 1, 2, 3, 0xFF, 0xD9)
	path = filepath.Join(t.TempDir(), "PXL_1.MP.jpg")
	if err := os.WriteFile(path, append(append([]byte{}, still...), video...), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, int64(len(still)), int64(len(video))
}

func TestMotionVideoFallsBackToOriginal(t *testing.T) {
	for name, command := range map[string]string{
		"no task":         "",
		"unusable result": `printf broken > "{{.result_folder}}/{{.name}}.mp4"`,
		"failing command": "false",
	} {
		t.Run(name, func(t *testing.T) {
			prepareJobEnv(t)
			if command != "" {
				config.Tasks = []*Task{{Name: name, Extensions: []string{"mp4"}, CommandTemplate: template.Must(template.New("").Parse(command))}}
			}
			var uploads []receivedUpload
			stubUpstream(t, &uploads)
			path, stillSize, videoSize := syntheticMotionPhoto(t)
			if err := newJob(uploadRequest(t, path), httptest.NewRecorder(), newCustomLogger(baseLogger, "")); err != nil {
				t.Fatal(err)
			}
			if len(uploads) != 2 {
				t.Fatalf("got %d uploads, want 2", len(uploads))
			}
			if uploads[0].size != videoSize || uploads[0].filename != "PXL_1.MP.mp4" {
				t.Errorf("video = %s (%d bytes), want the original %d bytes", uploads[0].filename, uploads[0].size, videoSize)
			}
			if uploads[1].size != stillSize || uploads[1].fields["livePhotoVideoId"] == "" {
				t.Errorf("still = %d bytes, fields %v", uploads[1].size, uploads[1].fields)
			}
		})
	}
}

func TestRejectedStillRemovesOnlyNewVideo(t *testing.T) {
	for status, wantDeleted := range map[string]int{"created": 1, "duplicate": 0} {
		t.Run(status, func(t *testing.T) {
			prepareJobEnv(t)
			posts, deleted := 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete {
					deleted++
					return
				}
				if posts++; posts > 1 {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(assetMediaResponse{ID: "video-1", Status: status})
			}))
			defer server.Close()
			upstreamURL = server.URL
			path, _, _ := syntheticMotionPhoto(t)
			if err := newJob(uploadRequest(t, path), httptest.NewRecorder(), newCustomLogger(baseLogger, "")); err == nil {
				t.Error("newJob reported success although the still image was rejected")
			}
			if deleted != wantDeleted {
				t.Errorf("got %d deletions, want %d", deleted, wantDeleted)
			}
		})
	}
}

func TestEmptyMotionVideoIsDropped(t *testing.T) {
	for name, tc := range map[string]struct {
		ffprobe string
		uploads int
	}{
		"no video track": {"exit 0", 1},
		"single frame":   {"echo 1", 1},
		"playable":       {"echo 90", 2},
		"unreadable":     {"exit 1", 2},
	} {
		t.Run(name, func(t *testing.T) {
			prepareJobEnv(t)
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "ffprobe"), []byte("#!/bin/sh\n"+tc.ffprobe+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			var uploads []receivedUpload
			stubUpstream(t, &uploads)
			path, stillSize, _ := syntheticMotionPhoto(t)
			if err := newJob(uploadRequest(t, path), httptest.NewRecorder(), newCustomLogger(baseLogger, "")); err != nil {
				t.Fatal(err)
			}
			if len(uploads) != tc.uploads {
				t.Fatalf("got %d uploads, want %d", len(uploads), tc.uploads)
			}
			still := uploads[len(uploads)-1]
			if still.size != stillSize || (still.fields["livePhotoVideoId"] != "") != (tc.uploads == 2) {
				t.Errorf("still = %d bytes, fields %v", still.size, still.fields)
			}
		})
	}
}

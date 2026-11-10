package dlna

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path string, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanMediaFiltersAndTree(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "Movie.mp4"), "movie")
	writeTestFile(t, filepath.Join(root, "trailer.mkv"), "trailer")
	writeTestFile(t, filepath.Join(root, "song.mp3"), "song")
	writeTestFile(t, filepath.Join(root, "photo.jpg"), "photo")
	writeTestFile(t, filepath.Join(root, "ignored.part"), "part")
	writeTestFile(t, filepath.Join(root, "note.txt"), "text")
	writeTestFile(t, filepath.Join(root, "Series", "ep1.avi"), "episode")
	writeTestFile(t, filepath.Join(root, "Series", ".hidden.mp4"), "hidden")
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	idx, err := scanMedia(root)
	if err != nil {
		t.Fatal(err)
	}
	if idx.files != 5 {
		t.Fatalf("files = %d, want 5", idx.files)
	}
	if len(idx.root.children) != 5 { // Series + 4 root files
		t.Fatalf("root children = %d", len(idx.root.children))
	}
	if idx.nodes[idFor("Series", true)] == nil {
		t.Fatal("series directory not indexed")
	}
	if idx.nodes[idFor("ignored.part", false)] != nil {
		t.Fatal(".part was indexed")
	}
	if idx.nodes[idFor("", true)] != nil {
		t.Fatal("root should not have a generated dir id")
	}
}

func TestBrowseAndRange(t *testing.T) {
	root := t.TempDir()
	data := "0123456789abcdef"
	writeTestFile(t, filepath.Join(root, "Movie.mp4"), data)
	idx, err := scanMedia(root)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Config{Enabled: true, Root: root, FriendlyName: "MuleZ Test", DisableSSDP: true})
	s.index = idx
	ts := httptest.NewServer(s.handler())
	defer ts.Close()
	s.baseURL = ts.URL

	req := `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:Browse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1"><ObjectID>0</ObjectID><BrowseFlag>BrowseDirectChildren</BrowseFlag><Filter>*</Filter><StartingIndex>0</StartingIndex><RequestedCount>10</RequestedCount><SortCriteria></SortCriteria></u:Browse></s:Body></s:Envelope>`
	browseReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/ctl/ContentDir", strings.NewReader(req))
	browseReq.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	browseReq.Header.Set("SOAPAction", `"urn:schemas-upnp-org:service:ContentDirectory:1#Browse"`)
	resp, err := http.DefaultClient.Do(browseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Browse status = %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "Movie.mp4") || !strings.Contains(string(body), "video/mp4") {
		t.Fatalf("Browse body = %s", body)
	}

	var file *mediaNode
	for _, n := range idx.root.children {
		if n.name == "Movie.mp4" {
			file = n
		}
	}
	if file == nil {
		t.Fatal("movie node missing")
	}
	rangeReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/MediaItems/"+file.id+"/Movie.mp4", nil)
	rangeReq.Header.Set("Range", "bytes=0-3")
	rangeResp, err := http.DefaultClient.Do(rangeReq)
	if err != nil {
		t.Fatal(err)
	}
	defer rangeResp.Body.Close()
	if rangeResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("Range status = %d", rangeResp.StatusCode)
	}
	got, err := io.ReadAll(rangeResp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "0123" {
		t.Fatalf("Range body = %q", got)
	}
}

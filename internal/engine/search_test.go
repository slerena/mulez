package engine

import (
	"testing"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/wire"
)

func TestSearchResultFromED2K(t *testing.T) {
	h := hash.Sum([]byte("search test"))
	r := ed2k.SearchResult{
		Hash:     h,
		ClientID: 0x01020304,
		Port:     4662,
		Tags: []wire.Tag{
			wire.NewTagString(ed2k.TagFileName, "video.mkv"),
			wire.NewTagUint32(ed2k.TagFileSize, 1234),
			wire.NewTagString(ed2k.TagFileType, "Video"),
			wire.NewTagUint32(ed2k.TagFileSources, 7),
		},
	}
	got := searchResultFromED2K(r)
	if got.Hash != h.String() || got.Name != "video.mkv" || got.Size != 1234 {
		t.Fatalf("unexpected result: %+v", got)
	}
	if got.Type != "Vídeo" || got.Sources != 7 || got.ClientID != r.ClientID || got.Port != r.Port {
		t.Fatalf("type/sources not parsed: %+v", got)
	}
}

func TestSearchResultTypeFallback(t *testing.T) {
	h := hash.Sum([]byte("fallback"))
	r := ed2k.SearchResult{
		Hash:     h,
		ClientID: 1,
		Tags: []wire.Tag{
			wire.NewTagString(ed2k.TagFileName, "album.flac"),
			wire.NewTagUint32(ed2k.TagFileSize, 10),
		},
	}
	got := searchResultFromED2K(r)
	if got.Type != "Audio" {
		t.Fatalf("type = %q, want Audio", got.Type)
	}
	if got.Sources != 1 {
		t.Fatalf("sources = %d, want 1 (reporting peer)", got.Sources)
	}
}

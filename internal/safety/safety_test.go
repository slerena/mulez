package safety

import "testing"

func TestDoubleExtensionIsFake(t *testing.T) {
	r := AnalyzeName("Pelicula.2024.1080p.mkv.exe", 0)
	if r.Verdict != VerdictFake {
		t.Fatalf("verdict = %s score=%d reasons=%+v", r.Verdict, r.Score, r.Reasons)
	}
}

func TestCleanNameIsUnknown(t *testing.T) {
	r := AnalyzeName("Pelicula.2024.1080p.mkv", 0)
	if r.Verdict != VerdictUnknown || r.Score != 0 {
		t.Fatalf("verdict = %s score=%d reasons=%+v", r.Verdict, r.Score, r.Reasons)
	}
}

func TestImpossibleSizeFor1080p(t *testing.T) {
	r := AnalyzeName("Pelicula.2024.1080p.BluRay.x264.mkv", 40<<20)
	if r.Score < 25 || r.Verdict == VerdictUnknown {
		t.Fatalf("verdict = %s score=%d reasons=%+v", r.Verdict, r.Score, r.Reasons)
	}
}

func TestTorrentWithExecutableInMedia(t *testing.T) {
	r := AnalyzeTorrent("Pelicula 2024 1080p", []TorrentFile{
		{Path: "Pelicula.2024.1080p.mkv", Size: 2 << 30},
		{Path: "Leeme.mp4.exe", Size: 2 << 20},
	})
	if r.Verdict != VerdictFake {
		t.Fatalf("verdict = %s score=%d reasons=%+v", r.Verdict, r.Score, r.Reasons)
	}
}

func TestCleanTorrentIsUnknown(t *testing.T) {
	r := AnalyzeTorrent("Pelicula 2024 1080p", []TorrentFile{
		{Path: "Pelicula.2024.1080p.mkv", Size: 2 << 30},
		{Path: "Pelicula.2024.1080p.es.srt", Size: 100 << 10},
	})
	if r.Verdict != VerdictUnknown {
		t.Fatalf("verdict = %s score=%d reasons=%+v", r.Verdict, r.Score, r.Reasons)
	}
}

func TestHeaderExeNamedAvi(t *testing.T) {
	r := AnalyzeED2K(ED2KObservations{
		Name:   "Pelicula.avi",
		Size:   700 << 20,
		Header: []byte("MZ\x90\x00this is a windows executable"),
	})
	if r.Verdict != VerdictFake {
		t.Fatalf("verdict = %s score=%d reasons=%+v", r.Verdict, r.Score, r.Reasons)
	}
}

func TestHeaderAviNamedMkvOnlyWarnsExtension(t *testing.T) {
	header := []byte("RIFF\x00\x00\x00\x00AVI LIST")
	r := AnalyzeED2K(ED2KObservations{Name: "Pelicula.mkv", Size: 700 << 20, Header: header})
	if r.Score != 8 {
		t.Fatalf("score = %d reasons=%+v", r.Score, r.Reasons)
	}
}

func TestED2KNameDisparity(t *testing.T) {
	r := AnalyzeED2K(ED2KObservations{
		Name:  "Dark.Matter.2024.S02E03.1080p.mkv",
		Size:  2 << 30,
		Names: []string{"Otro.Titulo.Completamente.Distinto.2020.avi"},
	})
	if r.Verdict != VerdictSuspect && r.Verdict != VerdictFake {
		t.Fatalf("verdict = %s score=%d reasons=%+v", r.Verdict, r.Score, r.Reasons)
	}
}

func TestED2KFakeRating(t *testing.T) {
	r := AnalyzeED2K(ED2KObservations{
		Name:    "Pelicula.avi",
		Size:    700 << 20,
		Ratings: map[int]int{1: 2},
	})
	if r.Verdict != VerdictFake {
		t.Fatalf("verdict = %s score=%d reasons=%+v", r.Verdict, r.Score, r.Reasons)
	}
	if r.Comments != nil && len(r.Comments) != 0 {
		t.Fatalf("unexpected comments: %+v", r.Comments)
	}
}

func TestED2KGoodRatingIsGenuine(t *testing.T) {
	r := AnalyzeED2K(ED2KObservations{
		Name:    "Pelicula.avi",
		Size:    700 << 20,
		Ratings: map[int]int{5: 3},
	})
	if r.Verdict != VerdictGenuine {
		t.Fatalf("verdict = %s score=%d reasons=%+v", r.Verdict, r.Score, r.Reasons)
	}
}

func TestMergeCombinesReasons(t *testing.T) {
	local := AnalyzeName("Pelicula.1080p.mkv", 40<<20)
	remote := finalize(&Report{Reasons: []Reason{{Text: "VeriPLUS: verificado", Points: -15, Source: "VeriPLUS"}}})
	r := Merge(local, remote)
	if r.Score != 20 || r.Verdict != VerdictUnknown && r.Verdict != VerdictGenuine {
		// 35 - 15 = 20, no positives other than verified -> genuine
		if r.Verdict != VerdictGenuine {
			t.Fatalf("verdict = %s score=%d reasons=%+v", r.Verdict, r.Score, r.Reasons)
		}
	}
}

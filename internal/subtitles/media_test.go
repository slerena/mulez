package subtitles

import "testing"

func TestParseMediaName(t *testing.T) {
	cases := []struct {
		name string
		info MediaInfo
	}{
		{"The.Show.S01E02.1080p.WEB-DL.mkv", MediaInfo{Title: "The Show", Season: 1, Episode: 2}},
		{"Show - 1x02 - Title.mkv", MediaInfo{Title: "Show", Season: 1, Episode: 2}},
		{"Movie.2020.1080p.BluRay.x264.mkv", MediaInfo{Title: "Movie", Year: 2020}},
		{"[kad emule-qt.org] El secreto (Le secret) (2000) 512x304.mkv", MediaInfo{Title: "El secreto Le secret", Year: 2000}},
	}
	for _, tc := range cases {
		got := ParseMediaName(tc.name)
		if got.Title != tc.info.Title || got.Year != tc.info.Year || got.Season != tc.info.Season || got.Episode != tc.info.Episode {
			t.Fatalf("%s: got %+v, want %+v", tc.name, got, tc.info)
		}
	}
}

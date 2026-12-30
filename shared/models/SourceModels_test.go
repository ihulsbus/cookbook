package models

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeSource(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		source  RecipeSourceDTO
		want    RecipeSourceDTO
		wantErr string
	}{
		{name: "own", source: RecipeSourceDTO{Type: SourceOwn}, want: RecipeSourceDTO{Type: SourceOwn}},
		{name: "blank fields count as absent", source: RecipeSourceDTO{Type: SourceOwn, Title: "  "}, want: RecipeSourceDTO{Type: SourceOwn}},
		{name: "own with a title", source: RecipeSourceDTO{Type: SourceOwn, Title: "a"}, wantErr: "title is not allowed for type own"},
		{
			name:   "website",
			source: RecipeSourceDTO{Type: SourceWebsite, URL: " https://example.com/pie?x=1 "},
			want:   RecipeSourceDTO{Type: SourceWebsite, URL: "https://example.com/pie?x=1"},
		},
		{name: "website without url", source: RecipeSourceDTO{Type: SourceWebsite, Title: "a"}, wantErr: "url is required for type website"},
		{name: "website with isbn", source: RecipeSourceDTO{Type: SourceWebsite, URL: "https://a.nl", ISBN: "0306406152"}, wantErr: "isbn is not allowed for type website"},
		{name: "website with page", source: RecipeSourceDTO{Type: SourceWebsite, URL: "https://a.nl", Page: "1"}, wantErr: "page is not allowed for type website"},
		{
			name:   "book",
			source: RecipeSourceDTO{Type: SourceBook, Title: " Pies ", Author: "A. Baker", ISBN: "0-306-40615-2", Page: "112-113", BookURL: "https://evil.example"},
			want:   RecipeSourceDTO{Type: SourceBook, Title: "Pies", Author: "A. Baker", ISBN: "9780306406157", Page: "112-113"},
		},
		{name: "book without title", source: RecipeSourceDTO{Type: SourceBook}, wantErr: "title is required for type book"},
		{name: "book with issue", source: RecipeSourceDTO{Type: SourceBook, Title: "a", Issue: "1"}, wantErr: "issue is not allowed for type book"},
		{name: "book with a wrong isbn", source: RecipeSourceDTO{Type: SourceBook, Title: "a", ISBN: "0-306-40615-3"}, wantErr: "isbn is not a valid"},
		{
			name:   "magazine",
			source: RecipeSourceDTO{Type: SourceMagazine, Title: "Bake", Issue: "2026-04", Page: "8"},
			want:   RecipeSourceDTO{Type: SourceMagazine, Title: "Bake", Issue: "2026-04", Page: "8"},
		},
		{name: "magazine with isbn", source: RecipeSourceDTO{Type: SourceMagazine, Title: "a", ISBN: "0306406152"}, wantErr: "isbn is not allowed"},
		{name: "other without title", source: RecipeSourceDTO{Type: SourceOther}, wantErr: "title is required for type other"},
		{name: "other with page", source: RecipeSourceDTO{Type: SourceOther, Title: "a", Page: "1"}, wantErr: "page is not allowed for type other"},
		{name: "no type", source: RecipeSourceDTO{Title: "a"}, wantErr: "type must be one of"},
		{name: "unknown type", source: RecipeSourceDTO{Type: "podcast", Title: "a"}, wantErr: "type must be one of"},
		{name: "title too long", source: RecipeSourceDTO{Type: SourceOther, Title: strings.Repeat("é", 256)}, wantErr: "title must not be longer than 255"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tt.source.Normalize()
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestNormalizeSource_URL(t *testing.T) {
	t.Parallel()

	for raw, valid := range map[string]bool{
		"http://example.com":           true,
		"HTTPS://example.com/a":        true,
		"javascript:alert(1)":          false,
		"JavaScript://example.com/%0a": false,
		"data:text/html,x":             false,
		"ftp://example.com":            false,
		"//example.com":                false,
		"/recipes/1":                   false,
		"example.com":                  false,
		"https://":                     false,
		"https:example.com":            false,
	} {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()
			_, err := RecipeSourceDTO{Type: SourceWebsite, URL: raw}.Normalize()
			assert.Equal(t, valid, err == nil, "error: %v", err)
		})
	}
}

func TestNormalizeISBN(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]string{
		"0-306-40615-2":     "9780306406157",
		"0306406152":        "9780306406157",
		"0 306 40615 2":     "9780306406157",
		"978-0-306-40615-7": "9780306406157",
		"9780306406157":     "9780306406157",
		"0-8044-2957-X":     "9780804429573",
		"080442957x":        "9780804429573",
		"979-10-90636-07-1": "9791090636071",
		"0-306-40615-3":     "",
		"9780306406158":     "",
		"X306406152":        "",
		"030640615":         "",
		"97803064061570":    "",
		"4006381333931":     "", // valid check digit, but not a book
		"٠٣٠٦٤":             "",
		"abcdefghij":        "",
	} {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()
			got, ok := normalizeISBN(raw)
			assert.Equal(t, want != "", ok)
			if ok {
				assert.Equal(t, want, got)
			}
		})
	}
}

func TestOptionalSource_JSON(t *testing.T) {
	t.Parallel()

	for body, want := range map[string]OptionalSource{
		`{}`:                        {},
		`{"source":null}`:           {Set: true},
		`{"source":{"type":"own"}}`: {Set: true, Value: &RecipeSourceDTO{Type: SourceOwn}},
	} {
		t.Run(body, func(t *testing.T) {
			t.Parallel()
			type holder struct {
				Source OptionalSource `json:"source,omitzero"`
			}
			var got holder
			require.NoError(t, json.Unmarshal([]byte(body), &got))
			assert.Equal(t, want, got.Source)

			again, err := json.Marshal(got)
			require.NoError(t, err)
			assert.JSONEq(t, body, string(again), "must survive being passed on by the BFF")
		})
	}
}

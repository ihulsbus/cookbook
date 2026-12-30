package models

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

// SourceType says what kind of source a recipe comes from.
type SourceType string

const (
	SourceOwn      SourceType = "own"
	SourceWebsite  SourceType = "website"
	SourceBook     SourceType = "book"
	SourceMagazine SourceType = "magazine"
	SourceOther    SourceType = "other"
)

// Longest values accepted for the free text of a source, in characters.
const (
	maxSourceText    = 255
	maxSourceURL     = 2048
	maxSourceLocator = 50
)

// RecipeSource is where a recipe comes from, as stored with it. An empty Type
// means that the recipe has no source.
type RecipeSource struct {
	Type   SourceType `gorm:"type:varchar(10)"`
	Title  string     `gorm:"type:text"`
	Author string     `gorm:"type:text"`
	URL    string     `gorm:"column:url;type:text"`
	ISBN   string     `gorm:"column:isbn;type:varchar(13)"`
	Issue  string     `gorm:"type:text"`
	Page   string     `gorm:"type:text"`
}

// ConvertToDTO returns the source for a response: always set, and null for a
// recipe without a source.
func (s RecipeSource) ConvertToDTO() OptionalSource {
	if s.Type == "" {
		return OptionalSource{Set: true}
	}
	return OptionalSource{Set: true, Value: &RecipeSourceDTO{
		Type: s.Type, Title: s.Title, Author: s.Author, URL: s.URL,
		ISBN: s.ISBN, Issue: s.Issue, Page: s.Page,
	}}
}

// RecipeSourceDTO is where a recipe comes from. Which fields may be used
// depends on the type, see Normalize.
type RecipeSourceDTO struct {
	Type   SourceType `json:"type" example:"book"`
	Title  string     `json:"title,omitempty"`
	Author string     `json:"author,omitempty"`
	URL    string     `json:"url,omitempty"`
	ISBN   string     `json:"isbn,omitempty" example:"9780306406157"`
	Issue  string     `json:"issue,omitempty" example:"2026-04"`
	Page   string     `json:"page,omitempty" example:"112-113"`
	// BookURL links to a shop that sells the book with this ISBN. Read-only.
	BookURL string `json:"book_url,omitempty"`
}

// ConvertFromDTO drops BookURL, which is never stored.
func (s RecipeSourceDTO) ConvertFromDTO() RecipeSource {
	return RecipeSource{
		Type: s.Type, Title: s.Title, Author: s.Author, URL: s.URL,
		ISBN: s.ISBN, Issue: s.Issue, Page: s.Page,
	}
}

// OptionalSource tells a source that is absent from a request (Set is false),
// and so stays as it is, from one that is null and has to be removed.
type OptionalSource struct {
	Set   bool
	Value *RecipeSourceDTO
}

// IsZero makes `omitzero` leave out a source that is not set.
func (o OptionalSource) IsZero() bool { return !o.Set }

// MarshalJSON writes the source itself, or null.
func (o OptionalSource) MarshalJSON() ([]byte, error) { return json.Marshal(o.Value) }

// UnmarshalJSON is only called for a source that is present, null included.
func (o *OptionalSource) UnmarshalJSON(data []byte) error {
	o.Set = true
	o.Value = nil
	return json.Unmarshal(data, &o.Value)
}

// sourceField is one field of a source and the rules it has to follow.
type sourceField struct {
	name     string
	value    *string
	limit    int
	allowed  []SourceType
	required []SourceType
}

func (s *RecipeSourceDTO) fields() []sourceField {
	published := []SourceType{SourceBook, SourceMagazine}
	titled := []SourceType{SourceBook, SourceMagazine, SourceOther}
	notOwn := []SourceType{SourceWebsite, SourceBook, SourceMagazine, SourceOther}

	return []sourceField{
		{name: "title", value: &s.Title, limit: maxSourceText, allowed: notOwn, required: titled},
		{name: "author", value: &s.Author, limit: maxSourceText, allowed: notOwn},
		{name: "url", value: &s.URL, limit: maxSourceURL, allowed: notOwn, required: []SourceType{SourceWebsite}},
		{name: "isbn", value: &s.ISBN, limit: maxSourceLocator, allowed: []SourceType{SourceBook}},
		{name: "issue", value: &s.Issue, limit: maxSourceLocator, allowed: []SourceType{SourceMagazine}},
		{name: "page", value: &s.Page, limit: maxSourceLocator, allowed: published},
	}
}

// Normalize returns the source as it is stored: without surrounding blanks and
// with the ISBN as 13 digits. It returns an error for a source with an unknown
// type, a missing or invalid field, or a field that its type does not have.
func (s RecipeSourceDTO) Normalize() (RecipeSourceDTO, error) {
	switch s.Type {
	case SourceOwn, SourceWebsite, SourceBook, SourceMagazine, SourceOther:
	default:
		return RecipeSourceDTO{}, fmt.Errorf("type must be one of: own, website, book, magazine, other")
	}

	s.BookURL = ""
	for _, field := range s.fields() {
		*field.value = strings.TrimSpace(*field.value)
		switch {
		case *field.value == "" && hasType(field.required, s.Type):
			return RecipeSourceDTO{}, fmt.Errorf("%s is required for type %s", field.name, s.Type)
		case *field.value != "" && !hasType(field.allowed, s.Type):
			return RecipeSourceDTO{}, fmt.Errorf("%s is not allowed for type %s", field.name, s.Type)
		case utf8.RuneCountInString(*field.value) > field.limit:
			return RecipeSourceDTO{}, fmt.Errorf("%s must not be longer than %d characters", field.name, field.limit)
		}
	}

	if s.URL != "" && !isWebURL(s.URL) {
		return RecipeSourceDTO{}, fmt.Errorf("url must be an absolute http or https URL")
	}
	if s.ISBN != "" {
		isbn, ok := normalizeISBN(s.ISBN)
		if !ok {
			return RecipeSourceDTO{}, fmt.Errorf("isbn is not a valid ISBN-10 or ISBN-13")
		}
		s.ISBN = isbn
	}
	return s, nil
}

func hasType(types []SourceType, wanted SourceType) bool {
	for _, t := range types {
		if t == wanted {
			return true
		}
	}
	return false
}

// isWebURL reports whether raw is safe to use as a link: anything but http and
// https, such as javascript:, could run code when it is clicked.
func isWebURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Hostname() != ""
}

// normalizeISBN checks an ISBN-10 or ISBN-13, written with or without hyphens
// and spaces, and returns it as the 13 digits of an ISBN-13.
func normalizeISBN(raw string) (string, bool) {
	isbn := strings.NewReplacer("-", "", " ", "").Replace(raw)

	switch len(isbn) {
	case 10:
		if !validISBN10(isbn) {
			return "", false
		}
		body := "978" + isbn[:9]
		return body + string(isbn13CheckDigit(body)), true
	case 13:
		// The two prefixes of books; other numbers belong to other products.
		if !onlyDigits(isbn) || !(strings.HasPrefix(isbn, "978") || strings.HasPrefix(isbn, "979")) {
			return "", false
		}
		return isbn, isbn[12] == isbn13CheckDigit(isbn[:12])
	default:
		return "", false
	}
}

// validISBN10 expects 10 characters. The last one is X when the check digit
// is 10.
func validISBN10(isbn string) bool {
	if !onlyDigits(isbn[:9]) {
		return false
	}

	sum := 0
	for i := range 9 {
		sum += (10 - i) * int(isbn[i]-'0')
	}
	switch last := isbn[9]; {
	case last == 'X' || last == 'x':
		sum += 10
	case last >= '0' && last <= '9':
		sum += int(last - '0')
	default:
		return false
	}
	return sum%11 == 0
}

// isbn13CheckDigit expects the first 12 digits.
func isbn13CheckDigit(digits string) byte {
	sum := 0
	for i := range 12 {
		weight := 1
		if i%2 == 1 {
			weight = 3
		}
		sum += weight * int(digits[i]-'0')
	}
	return byte('0' + (10-sum%10)%10)
}

func onlyDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

package services

import (
	"errors"
	"net/url"
	"strings"

	m "github.com/ihulsbus/cookbook/shared/models"
)

const isbnPlaceholder = "{isbn}"

// DefaultBookURLTemplate finds a book at Libris.
const DefaultBookURLTemplate = "https://libris.nl/zoek?q=" + isbnPlaceholder

// InvalidSourceError is a recipe source that cannot be stored as it is.
type InvalidSourceError struct{ Reason error }

// Error implements the error interface.
func (e *InvalidSourceError) Error() string { return "source: " + e.Reason.Error() }

// WithBookURLTemplate sets the address of the shop that books are linked to,
// with {isbn} where the ISBN goes. Empty keeps DefaultBookURLTemplate.
func WithBookURLTemplate(template string) Option {
	return func(s *RecipeService) {
		if template != "" {
			s.bookURLTemplate = template
		}
	}
}

// CheckBookURLTemplate reports why template cannot be used for book links.
func CheckBookURLTemplate(template string) error {
	if !strings.Contains(template, isbnPlaceholder) {
		return errors.New("it does not contain " + isbnPlaceholder)
	}
	parsed, err := url.Parse(strings.ReplaceAll(template, isbnPlaceholder, "9780306406157"))
	if err != nil {
		return err
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return errors.New("it is not an absolute http or https URL")
	}
	return nil
}

// toDTO converts a stored recipe for a response, with the link to its book.
func (s RecipeService) toDTO(recipe m.Recipe) m.RecipeDTO {
	dto := recipe.ConvertToDTO()
	if source := dto.Source.Value; source != nil && source.ISBN != "" {
		source.BookURL = strings.ReplaceAll(s.bookURLTemplate, isbnPlaceholder, source.ISBN)
	}
	return dto
}

func (s RecipeService) toDTOs(recipes []m.Recipe) []m.RecipeDTO {
	var dtos []m.RecipeDTO
	for _, recipe := range recipes {
		dtos = append(dtos, s.toDTO(recipe))
	}
	return dtos
}

// normalizeSource checks a submitted source and brings it in the form it is
// stored in. One that is not set, or null, is returned as it is.
func normalizeSource(source m.OptionalSource) (m.OptionalSource, error) {
	if source.Value == nil {
		return source, nil
	}
	normalized, err := source.Value.Normalize()
	if err != nil {
		return m.OptionalSource{}, &InvalidSourceError{Reason: err}
	}
	return m.OptionalSource{Set: true, Value: &normalized}, nil
}

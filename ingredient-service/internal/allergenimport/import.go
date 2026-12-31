// Package allergenimport fills in the allergens of the ingredients in the
// catalog from a list that a person has checked.
package allergenimport

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
)

// freeFromRest in the last column means every allergen that is not contained,
// apart from those after except.
const (
	freeFromRest = "rest"
	except       = "except"
)

const pageSize = 100

// header is the first line of the list.
var header = []string{"names", "contains", "free"}

// Row is what the list says about one ingredient.
type Row struct {
	Line int
	// Names are the names that the ingredient can have in the catalog.
	Names  []string
	States m.AllergenStates
}

// Catalog finds ingredients. A name matches whatever its case, accents and
// spacing. FindByNormalizedName returns an empty ingredient when there is none.
type Catalog interface {
	FindByNormalizedName(name string) (m.Ingredient, error)
	FindAll(pagination m.PaginationRequest, query string) ([]m.Ingredient, int64, error)
}

// Store reads and changes the allergens of ingredients.
type Store interface {
	FindByIngredients(ingredientIDs []uuid.UUID) (map[uuid.UUID]m.AllergenStates, error)
	Update(ingredientID, by uuid.UUID, change func(current m.AllergenStates) m.AllergenStates) (m.AllergenStates, error)
}

// Parse reads the list: CSV with the names of an ingredient separated by "|",
// the allergens it contains separated by spaces, and those it is free from,
// "rest", or "rest except" and those that are unknown. Lines that start with # are skipped. What a line does not name stays
// unknown. Any mistake is an error, so that nothing is stored from a wrong list.
func Parse(list io.Reader) ([]Row, error) {
	reader := csv.NewReader(list)
	reader.Comment = '#'
	reader.FieldsPerRecord = len(header)

	first, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read the list: %w", err)
	}
	if !slices.Equal(first, header) {
		return nil, fmt.Errorf("the list must start with %q", strings.Join(header, ","))
	}

	var rows []Row
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		line, _ := reader.FieldPos(0)
		row, err := parseRow(record)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		row.Line = line
		rows = append(rows, row)
	}
}

func parseRow(record []string) (Row, error) {
	row := Row{States: m.AllergenStates{}}
	for _, name := range strings.Split(record[0], "|") {
		if name = strings.TrimSpace(name); name == "" {
			return Row{}, errors.New("a name is empty")
		}
		row.Names = append(row.Names, name)
	}

	if err := row.set(record[1], m.AllergenContains); err != nil {
		return Row{}, err
	}
	rest, isRest := strings.CutPrefix(strings.TrimSpace(record[2]), freeFromRest)
	if !isRest {
		return row, row.set(record[2], m.AllergenFree)
	}

	exceptions := strings.Fields(rest)
	if len(exceptions) == 1 || (len(exceptions) > 0 && exceptions[0] != except) {
		return Row{}, fmt.Errorf("%q must be %q, or %q with allergens after it", record[2], freeFromRest, freeFromRest+" "+except)
	}
	if len(exceptions) > 0 {
		if err := row.set(strings.Join(exceptions[1:], " "), m.AllergenUnknown); err != nil {
			return Row{}, err
		}
	}
	for _, allergen := range m.Allergens {
		if _, mentioned := row.States[allergen]; !mentioned {
			row.States[allergen] = m.AllergenFree
		}
	}
	return row, nil
}

func (r Row) set(allergens string, state m.AllergenState) error {
	for _, field := range strings.Fields(allergens) {
		allergen := m.Allergen(field)
		if !allergen.Valid() {
			return fmt.Errorf("unknown allergen %q", field)
		}
		if _, mentioned := r.States[allergen]; mentioned {
			return fmt.Errorf("allergen %q is given twice", field)
		}
		r.States[allergen] = state
	}
	return nil
}

// Run compares rows with the catalog and writes a report. Only with apply it
// stores the result, as changes by the system. It never changes an allergen
// that is already recorded, so it can run again after the list has grown.
func Run(rows []Row, catalog Catalog, store Store, apply bool, report io.Writer) error {
	matched, err := match(rows, catalog)
	if err != nil {
		return err
	}
	ingredients, err := allIngredients(catalog)
	if err != nil {
		return err
	}

	var updated int
	var incomplete []string
	for _, ingredient := range ingredients {
		found, err := store.FindByIngredients([]uuid.UUID{ingredient.ID})
		if err != nil {
			return fmt.Errorf("%s: %w", ingredient.Name, err)
		}
		current := found[ingredient.ID]
		after := current
		if row, ok := matched[ingredient.ID]; ok {
			after = fill(current, row.States)
			for _, allergen := range m.Allergens {
				if listed := row.States.Of(allergen); listed != m.AllergenUnknown && listed != after.Of(allergen) {
					fmt.Fprintf(report, "! %s: %s stays %q, but the list says %q\n", ingredient.Name, allergen, after.Of(allergen), listed)
				}
			}
			if len(after) > len(current) {
				if apply {
					if after, err = store.Update(ingredient.ID, changelog.System, func(current m.AllergenStates) m.AllergenStates {
						return fill(current, row.States)
					}); err != nil {
						return fmt.Errorf("%s: %w", ingredient.Name, err)
					}
				}
				updated++
				fmt.Fprintf(report, "+ %s: %s\n", ingredient.Name, describe(after))
			}
		}
		if len(after) < len(m.Allergens) {
			incomplete = append(incomplete, ingredient.Name)
		}
	}

	if len(incomplete) > 0 {
		fmt.Fprintln(report, "\nStill with unknown allergens. Add these to the list, or fill them in on the website:")
		for _, name := range incomplete {
			fmt.Fprintf(report, "? %s\n", name)
		}
	}
	verb := "can be filled in. Nothing is stored yet: run again with -apply"
	if apply {
		verb = "are filled in"
	}
	fmt.Fprintf(report, "\n%d of %d ingredients %s. %d still have unknown allergens.\n", updated, len(ingredients), verb, len(incomplete))
	return nil
}

// fill adds what listed knows to current, which wins when both know something.
func fill(current, listed m.AllergenStates) m.AllergenStates {
	filled := m.AllergenStates{}
	for _, allergen := range m.Allergens {
		state := current.Of(allergen)
		if state == m.AllergenUnknown {
			state = listed.Of(allergen)
		}
		if state != m.AllergenUnknown {
			filled[allergen] = state
		}
	}
	return filled
}

func describe(states m.AllergenStates) string {
	var contains, unknown []string
	for _, allergen := range m.Allergens {
		switch states.Of(allergen) {
		case m.AllergenContains:
			contains = append(contains, string(allergen))
		case m.AllergenUnknown:
			unknown = append(unknown, string(allergen))
		}
	}
	text := "contains none"
	if len(contains) > 0 {
		text = "contains " + strings.Join(contains, ", ")
	}
	if len(unknown) > 0 {
		text += "; unknown: " + strings.Join(unknown, ", ")
	}
	return text
}

// match finds the ingredient of each row. Two rows for the same one are an
// error, because they could contradict each other.
func match(rows []Row, catalog Catalog) (map[uuid.UUID]Row, error) {
	matched := make(map[uuid.UUID]Row)
	for _, row := range rows {
		for _, name := range row.Names {
			ingredient, err := catalog.FindByNormalizedName(name)
			if err != nil {
				return nil, fmt.Errorf("look up %q: %w", name, err)
			}
			if ingredient.ID == uuid.Nil {
				continue
			}
			if other, ok := matched[ingredient.ID]; ok && other.Line != row.Line {
				return nil, fmt.Errorf("lines %d and %d are both about %q", other.Line, row.Line, ingredient.Name)
			}
			matched[ingredient.ID] = row
		}
	}
	return matched, nil
}

func allIngredients(catalog Catalog) ([]m.Ingredient, error) {
	var all []m.Ingredient
	for page := 1; ; page++ {
		found, total, err := catalog.FindAll(m.PaginationRequest{Page: page, Limit: pageSize}, "")
		if err != nil {
			return nil, fmt.Errorf("read the catalog: %w", err)
		}
		all = append(all, found...)
		if len(found) == 0 || int64(len(all)) >= total {
			return all, nil
		}
	}
}

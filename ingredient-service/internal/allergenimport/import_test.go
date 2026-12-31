package allergenimport

import (
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ihulsbus/cookbook/shared/changelog"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// listPath is the list that is used in production.
const listPath = "../../allergens.csv"

// fakeCatalog holds ingredients and their allergens in memory.
type fakeCatalog struct {
	ingredients []m.Ingredient
	states      map[uuid.UUID]m.AllergenStates
	by          []uuid.UUID
}

func (f *fakeCatalog) FindByNormalizedName(name string) (m.Ingredient, error) {
	for _, ingredient := range f.ingredients {
		if strings.EqualFold(ingredient.Name, name) {
			return ingredient, nil
		}
	}
	return m.Ingredient{}, nil
}

func (f *fakeCatalog) FindAll(p m.PaginationRequest, _ string) ([]m.Ingredient, int64, error) {
	from := min(p.Offset(), len(f.ingredients))
	return f.ingredients[from:min(from+p.Limit, len(f.ingredients))], int64(len(f.ingredients)), nil
}

func (f *fakeCatalog) FindByIngredients([]uuid.UUID) (map[uuid.UUID]m.AllergenStates, error) {
	return f.states, nil
}

func (f *fakeCatalog) Update(id, by uuid.UUID, change func(m.AllergenStates) m.AllergenStates) (m.AllergenStates, error) {
	f.by = append(f.by, by)
	f.states[id] = change(f.states[id])
	return f.states[id], nil
}

func parse(t *testing.T, lines ...string) []Row {
	t.Helper()
	rows, err := Parse(strings.NewReader("names,contains,free\n" + strings.Join(lines, "\n")))
	require.NoError(t, err)
	return rows
}

func TestRun(t *testing.T) {
	t.Parallel()
	butter, stock, honey := m.Ingredient{ID: uuid.New(), Name: "Boter"}, m.Ingredient{ID: uuid.New(), Name: "Stock"}, m.Ingredient{ID: uuid.New(), Name: "Honey"}
	catalog := &fakeCatalog{
		ingredients: []m.Ingredient{butter, stock, honey},
		states:      map[uuid.UUID]m.AllergenStates{butter.ID: {"nuts": m.AllergenContains}},
	}
	rows := parse(t, "# a comment", "butter|boter,milk,rest", "stock,celery,", "caviar,fish,rest")
	var report strings.Builder

	require.NoError(t, Run(rows, catalog, catalog, false, &report))
	assert.Empty(t, catalog.by, "a dry run stores nothing")
	assert.Equal(t, `! Boter: nuts stays "contains", but the list says "free"
+ Boter: contains milk, nuts
+ Stock: contains celery; unknown: gluten, crustaceans, eggs, fish, peanuts, soy, milk, nuts, mustard, sesame, sulphites, lupin, molluscs

Still with unknown allergens. Add these to the list, or fill them in on the website:
? Stock
? Honey

2 of 3 ingredients can be filled in. Nothing is stored yet: run again with -apply. 2 still have unknown allergens.
`, report.String())

	report.Reset()
	require.NoError(t, Run(rows, catalog, catalog, true, &report))
	assert.Contains(t, report.String(), "2 of 3 ingredients are filled in.")
	assert.Equal(t, []uuid.UUID{changelog.System, changelog.System}, catalog.by)
	assert.Len(t, catalog.states[butter.ID], 14)
	assert.Equal(t, m.AllergenContains, catalog.states[butter.ID]["nuts"], "what is recorded wins")
	assert.Equal(t, m.AllergenStates{"celery": m.AllergenContains}, catalog.states[stock.ID])

	report.Reset()
	require.NoError(t, Run(rows, catalog, catalog, true, &report))
	assert.Contains(t, report.String(), "0 of 3 ingredients are filled in.", "it can run again")
	assert.Len(t, catalog.by, 2)
}

func TestRunRefusesTwoLinesForOneIngredient(t *testing.T) {
	t.Parallel()
	catalog := &fakeCatalog{ingredients: []m.Ingredient{{ID: uuid.New(), Name: "Milk"}}}

	err := Run(parse(t, "milk,milk,rest", "MILK,,rest"), catalog, catalog, true, &strings.Builder{})

	assert.EqualError(t, err, `lines 2 and 3 are both about "Milk"`)
	assert.Empty(t, catalog.by)
}

func TestParseRefusesMistakes(t *testing.T) {
	t.Parallel()
	for list, want := range map[string]string{
		"":                                      "read the list",
		"name,contains,free\n":                  "must start with",
		"names,contains,free\nmilk,mlik,\n":     `line 2: unknown allergen "mlik"`,
		"names,contains,free\nmilk,milk,milk\n": `line 2: allergen "milk" is given twice`,
		"names,contains,free\nmilk||cream,milk,\n":          "line 2: a name is empty",
		"names,contains,free\nmilk,milk,rest except milk\n": "is given twice",
		"names,contains,free\nmilk,milk,rest except\n":      "allergens after it",
		"names,contains,free\nmilk,milk,rest nuts\n":        "allergens after it",
		"names,contains,free\nmilk,milk,resting\n":          "allergens after it",
		"names,contains,free\nmilk,milk\n":                  "wrong number of fields",
	} {
		_, err := Parse(strings.NewReader(list))
		assert.ErrorContains(t, err, want)
	}
}

func TestParseFree(t *testing.T) {
	t.Parallel()
	rows := parse(t, "raisins,,rest except sulphites milk", "pasta,gluten,milk nuts", "stock,,")

	assert.Equal(t, m.AllergenUnknown, rows[0].States.Of("sulphites"))
	assert.Equal(t, m.AllergenUnknown, rows[0].States.Of("milk"))
	assert.Equal(t, m.AllergenFree, rows[0].States.Of("gluten"))
	assert.Equal(t, m.AllergenStates{"gluten": m.AllergenContains, "milk": m.AllergenFree, "nuts": m.AllergenFree}, rows[1].States)
	assert.Empty(t, rows[2].States)
}

func TestProductionListIsValid(t *testing.T) {
	t.Parallel()
	list, err := os.Open(listPath)
	require.NoError(t, err)
	defer list.Close()

	rows, err := Parse(list)
	require.NoError(t, err)
	lines := map[string]int{}
	for _, row := range rows {
		for _, name := range row.Names {
			key := strings.ToLower(name)
			assert.Zero(t, lines[key], "%q is on lines %d and %d", name, lines[key], row.Line)
			lines[key] = row.Line
		}
	}
}

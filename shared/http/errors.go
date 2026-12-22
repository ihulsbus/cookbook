package http

// RecipeNotFoundMessage is the error text of a 404 about the recipe itself.
// Some services also answer 404 when a recipe merely has no rows of their
// kind; callers compare the text to tell the two apart.
const RecipeNotFoundMessage = "recipe not found"

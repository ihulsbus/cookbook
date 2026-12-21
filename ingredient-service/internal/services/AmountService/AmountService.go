package services

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
)

type AmountRepository interface {
	Find(recipeID uuid.UUID) (*[]m.Amount, error)
	Create(amounts *[]m.Amount) (*[]m.Amount, error)
	Replace(recipeID uuid.UUID, amounts []m.Amount) error
	Delete(amounts m.Amount) error
}
type AmountService struct {
	repo AmountRepository
}

func NewAmountService(amountRepo AmountRepository) *AmountService {
	return &AmountService{
		repo: amountRepo,
	}
}

func (s AmountService) Find(recipeID uuid.UUID) (*[]m.AmountDTO, error) {

	if recipeID == uuid.Nil {
		return nil, errors.New("RecipeID is empty or invalid")
	}

	amounts, err := s.repo.Find(recipeID)
	if err != nil {
		switch err.Error() {
		case "not found":
			return nil, err
		default:
			return nil, fmt.Errorf("internal server error: %s", err.Error())
		}
	}

	amountDTO := m.Amount{}.ConvertAllToDTO(*amounts)
	return &amountDTO, nil
}

func (s AmountService) Create(recipeID uuid.UUID, amountsDTO *[]m.AmountDTO) (*[]m.AmountDTO, error) {
	_, err := s.Find(recipeID)

	if err == nil {
		return nil, errors.New("recipe has existing ingredients. Use update or delete first")
	}

	switch err.Error() {
	case "not found":
		amounts := m.AmountDTO{}.ConvertAllFromDTO(*amountsDTO)

		for i := range amounts {
			amounts[i].RecipeID = recipeID
		}

		amountsResponse, err := s.repo.Create(&amounts)
		if err != nil {
			return nil, err
		}

		amountDTO := m.Amount{}.ConvertAllToDTO(*amountsResponse)
		return &amountDTO, nil
	default:
		return nil, err
	}
}

// Update makes amountsDTO the recipe's complete set of amounts, whether or not
// it had any before. It is atomic and safe to repeat.
func (s AmountService) Update(recipeID uuid.UUID, amountsDTO *[]m.AmountDTO) (*[]m.AmountDTO, error) {
	amounts := m.AmountDTO{}.ConvertAllFromDTO(*amountsDTO)
	for i := range amounts {
		amounts[i].RecipeID = recipeID
	}

	if err := s.repo.Replace(recipeID, amounts); err != nil {
		return nil, fmt.Errorf("an error occured updating ingredients: %w", err)
	}

	updated := append([]m.AmountDTO{}, m.Amount{}.ConvertAllToDTO(amounts)...)
	return &updated, nil
}

func (s AmountService) Delete(recipeID uuid.UUID) error {
	amounts, err := s.repo.Find(recipeID)
	if err != nil {
		return err
	}

	deleteAmounts := *amounts

	for i := range deleteAmounts {
		err = s.repo.Delete(deleteAmounts[i])
		if err != nil {
			return err
		}
	}

	return nil
}

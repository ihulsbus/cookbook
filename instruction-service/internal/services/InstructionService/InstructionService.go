package services

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
)

type InstructionRepository interface {
	Find(entityID uuid.UUID) (*[]m.Instruction, error)
	Create(instruction *[]m.Instruction) (*[]m.Instruction, error)
	Replace(entityID uuid.UUID, instructions []m.Instruction) error
	Delete(instruction *[]m.Instruction) error
}

type InstructionService struct {
	repo InstructionRepository
}

// Recipe existence/access is not checked here - the router's
// authz.RequireRecipeAccess middleware already confirmed both
// before this is ever called.
func NewInstructionService(instructionRepo InstructionRepository) *InstructionService {
	return &InstructionService{
		repo: instructionRepo,
	}
}

func (s InstructionService) Find(recipeID uuid.UUID) (*[]m.InstructionDTO, error) {
	instruction, err := s.repo.Find(recipeID)
	if err != nil {
		switch err.Error() {
		case "not found":
			return nil, err
		default:
			return nil, errors.New("internal server error")
		}
	}

	instructionDTO := m.Instruction{}.ConvertAllToDTO(*instruction)
	return &instructionDTO, nil
}

func (s InstructionService) Create(entityID uuid.UUID, instructionDTO *[]m.InstructionDTO) (*[]m.InstructionDTO, error) {
	_, err := s.Find(entityID)
	if err == nil {
		return nil, errors.New("recipe has existing instructions. Use update or delete first")
	}

	instructions := m.InstructionDTO{}.ConvertAllFromDTO(*instructionDTO)

	// override any client-supplied entityID/type with the provided values
	for i := range instructions {
		instructions[i].EntityID = entityID
		instructions[i].EntityType = "recipe"
	}

	instructionResponse, err := s.repo.Create(&instructions)
	if err != nil {
		return nil, err
	}

	instructionResponseDTO := m.Instruction{}.ConvertAllToDTO(*instructionResponse)
	return &instructionResponseDTO, nil
}

// Update makes instructionDTO the recipe's complete set of instructions,
// whether or not it had any before. It is atomic and safe to repeat, but every
// instruction gets a new ID: the replaced rows are soft-deleted and still
// occupy theirs, so reusing the IDs a client read earlier would conflict.
func (s InstructionService) Update(entityID uuid.UUID, instructionDTO *[]m.InstructionDTO) (*[]m.InstructionDTO, error) {
	instructions := m.InstructionDTO{}.ConvertAllFromDTO(*instructionDTO)
	for i := range instructions {
		instructions[i].ID = uuid.Nil // BeforeCreate assigns a new one
		// override any client-supplied entityID/type with the provided values
		instructions[i].EntityID = entityID
		instructions[i].EntityType = "recipe"
	}

	if err := s.repo.Replace(entityID, instructions); err != nil {
		return nil, fmt.Errorf("an error occured updating instructions: %w", err)
	}

	updated := append([]m.InstructionDTO{}, m.Instruction{}.ConvertAllToDTO(instructions)...)
	return &updated, nil
}

func (s InstructionService) Delete(recipeID uuid.UUID) error {
	var err error

	instructions, err := s.repo.Find(recipeID)
	if err != nil {
		return errors.New("unable to find existing instruction. cannot delete something that does not exist")
	}

	err = s.repo.Delete(instructions)
	if err != nil {
		return err
	}

	return nil
}

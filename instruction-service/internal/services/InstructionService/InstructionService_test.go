package services

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
	"github.com/stretchr/testify/assert"
)

var (
	instruction = m.Instruction{
		ID:          uuid.New(),
		Sequence:    1,
		Description: "instruction",
		MediaID:     uuid.New(),
	}
	instructionArr = []m.Instruction{instruction}
)

type InstructionRepositoryMock struct{}

type ImageClientMock struct{}

func (InstructionRepositoryMock) Find(entityID uuid.UUID) (*[]m.Instruction, error) {
	switch instruction.Description {
	case "find":
		return &instructionArr, nil
	case "create":
		return nil, errors.New("not found")
	case "update":
		return &instructionArr, nil
	case "updateError":
		return &instructionArr, nil
	case "delete":
		return &instructionArr, nil
	case "deleteError":
		return &instructionArr, nil
	case "notfound":
		return nil, errors.New("not found")
	default:
		return nil, errors.New("error")
	}
}

func (InstructionRepositoryMock) Create(instructionInput *[]m.Instruction) (*[]m.Instruction, error) {
	switch instruction.Description {
	case "create":
		return instructionInput, nil
	case "update":
		return instructionInput, nil
	default:
		return nil, errors.New("error")
	}
}

func (InstructionRepositoryMock) Delete(_ *[]m.Instruction) error {
	switch instruction.Description {
	case "delete":
		return nil
	case "update":
		return nil
	default:
		return errors.New("error")
	}
}

func (InstructionRepositoryMock) Replace(uuid.UUID, []m.Instruction) error { return nil }

func TestFindInstruction_OK(t *testing.T) {
	s := NewInstructionService(&InstructionRepositoryMock{})

	instruction.Description = "find"
	result, err := s.Find(instruction.EntityID)

	assert.NoError(t, err)
	assert.IsType(t, &[]m.InstructionDTO{}, result)
}

func TestFindInstruction_NotFoundErr(t *testing.T) {
	s := NewInstructionService(&InstructionRepositoryMock{})

	instruction.Description = "notfound"
	result, err := s.Find(instruction.EntityID)

	assert.Error(t, err)
	assert.EqualError(t, err, "not found")
	assert.IsType(t, &[]m.InstructionDTO{}, result)
}

func TestFindInstruction_Err(t *testing.T) {
	s := NewInstructionService(&InstructionRepositoryMock{})

	instruction.Description = "error"
	result, err := s.Find(instruction.EntityID)

	assert.Error(t, err)
	assert.IsType(t, &[]m.InstructionDTO{}, result)
	assert.EqualError(t, err, "internal server error")

}

func TestCreateInstruction_OK(t *testing.T) {
	s := NewInstructionService(&InstructionRepositoryMock{})

	instruction.Description = "create"

	var instructionDTOArr []m.InstructionDTO
	instructionDTOArr = append(instructionDTOArr, instruction.ConvertToDTO())
	result, err := s.Create(instruction.EntityID, &instructionDTOArr)

	assert.NoError(t, err)
	assert.IsType(t, &[]m.InstructionDTO{}, result)
}

func TestCreateInstruction_Err(t *testing.T) {
	s := NewInstructionService(&InstructionRepositoryMock{})

	instruction.Description = "error"

	var instructionDTOArr []m.InstructionDTO
	instructionDTOArr = append(instructionDTOArr, instruction.ConvertToDTO())
	result, err := s.Create(instruction.EntityID, &instructionDTOArr)

	assert.Error(t, err)
	assert.IsType(t, &[]m.InstructionDTO{}, result)
	assert.EqualError(t, err, "error")
}

// replaceRecorder records what Update asks the repository to store.
type replaceRecorder struct {
	InstructionRepositoryMock
	entityID uuid.UUID
	stored   []m.Instruction
	err      error
}

func (r *replaceRecorder) Replace(entityID uuid.UUID, instructions []m.Instruction) error {
	r.entityID, r.stored = entityID, instructions
	return r.err
}

func TestUpdateInstruction(t *testing.T) {
	t.Parallel()

	recipeID, clientID := uuid.New(), uuid.New()

	t.Run("replaces, owning the entity and dropping client IDs", func(t *testing.T) {
		t.Parallel()
		repo := &replaceRecorder{}

		got, err := NewInstructionService(repo).Update(recipeID, &[]m.InstructionDTO{
			{ID: clientID, Sequence: 1, Description: "mix", EntityID: uuid.New(), EntityType: "other"},
		})

		assert.NoError(t, err)
		assert.Len(t, *got, 1)
		assert.Equal(t, recipeID, repo.entityID)
		assert.Equal(t, uuid.Nil, repo.stored[0].ID)
		assert.Equal(t, recipeID, repo.stored[0].EntityID)
		assert.Equal(t, "recipe", repo.stored[0].EntityType)
	})

	t.Run("an empty list clears and is not null", func(t *testing.T) {
		t.Parallel()
		got, err := NewInstructionService(&replaceRecorder{}).Update(recipeID, &[]m.InstructionDTO{})

		assert.NoError(t, err)
		assert.NotNil(t, *got)
		assert.Empty(t, *got)
	})

	t.Run("a failure is returned", func(t *testing.T) {
		t.Parallel()
		_, err := NewInstructionService(&replaceRecorder{err: errors.New("db down")}).Update(recipeID, &[]m.InstructionDTO{{Sequence: 1}})

		assert.EqualError(t, err, "an error occured updating instructions: db down")
	})
}

func TestDeleteInstruction_OK(t *testing.T) {
	s := NewInstructionService(&InstructionRepositoryMock{})

	instruction.Description = "delete"

	err := s.Delete(instruction.EntityID)

	assert.NoError(t, err)
}

func TestDeleteInstruction_FindErr(t *testing.T) {
	s := NewInstructionService(&InstructionRepositoryMock{})

	instruction.Description = "error"

	err := s.Delete(instruction.EntityID)

	assert.Error(t, err)
	assert.EqualError(t, err, "unable to find existing instruction. cannot delete something that does not exist")
}

func TestDeleteInstruction_DeleteErr(t *testing.T) {
	s := NewInstructionService(&InstructionRepositoryMock{})

	instruction.Description = "deleteError"

	err := s.Delete(instruction.EntityID)

	assert.Error(t, err)
	assert.EqualError(t, err, "error")
}

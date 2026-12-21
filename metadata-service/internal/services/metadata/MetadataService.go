package services

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
	m "github.com/ihulsbus/cookbook/shared/models"
)

type MetadataRepository interface {
	FindAll(pagination m.PaginationRequest) ([]m.RecipeMetadata, int64, error)
	FindByRecipeIDs(recipeIDs []uuid.UUID) ([]m.RecipeMetadata, error)
	FindSingle(recipeID uuid.UUID) (*m.RecipeMetadata, error)
	Create(meta *m.RecipeMetadata) (*m.RecipeMetadata, error)
	Update(meta *m.RecipeMetadata) (*m.RecipeMetadata, error)
	Delete(meta *m.RecipeMetadata) error
}

type MetadataService struct {
	repo MetadataRepository
}

// NewMetadataService creates a new MetadataService instance. Recipe
// existence/access is not checked here - the router's
// authz.RequireRecipeAccess middleware already confirmed both.
func NewMetadataService(metadataRepo MetadataRepository) *MetadataService {
	return &MetadataService{
		repo: metadataRepo,
	}
}

func (s *MetadataService) FindAll(pagination m.PaginationRequest) (m.PaginatedResponse[m.RecipeMetadataDTO], error) {

	result, total, err := s.repo.FindAll(pagination)
	if err != nil {
		return m.PaginatedResponse[m.RecipeMetadataDTO]{}, errors.New("internal server error")
	}

	return m.PaginatedResponse[m.RecipeMetadataDTO]{
		Data:       m.RecipeMetadata{}.ConvertAllToDTO(result),
		Pagination: m.NewPaginationMetadata(pagination.Page, pagination.Limit, total),
	}, nil
}

// FindByRecipeIDs returns the metadata of the given recipes. It does not check
// access: callers must pass only recipes the requester may read.
func (s *MetadataService) FindByRecipeIDs(recipeIDs []uuid.UUID) ([]m.RecipeMetadataDTO, error) {
	result, err := s.repo.FindByRecipeIDs(recipeIDs)
	if err != nil {
		return nil, errors.New("internal server error")
	}

	return m.RecipeMetadata{}.ConvertAllToDTO(result), nil
}

func (s *MetadataService) Find(recipeID uuid.UUID) (*m.RecipeMetadataDTO, error) {
	var metadataResult m.RecipeMetadataDTO
	if recipeID == uuid.Nil {
		return nil, fmt.Errorf("recipe id should not be nil")
	}

	result, err := s.repo.FindSingle(recipeID)
	if err != nil {
		return nil, err
	}

	metadataResult = result.ConvertToDTO()

	return &metadataResult, nil
}

func (s *MetadataService) Create(recipeID uuid.UUID, meta *m.RecipeMetadataDTO) (*m.RecipeMetadataDTO, error) {
	var metadata = meta.ConvertFromDTO()
	if recipeID == uuid.Nil {
		return nil, fmt.Errorf("recipe id should not be nil")
	}

	metadata.RecipeID = recipeID

	response, err := s.repo.Create(&metadata)
	if err != nil {
		return nil, err
	}
	metadataResponse := response.ConvertToDTO()
	return &metadataResponse, nil
}

// Update replaces the recipe's metadata, creating it if there is none yet. It
// is safe to repeat.
func (s *MetadataService) Update(recipeID uuid.UUID, meta *m.RecipeMetadataDTO) (*m.RecipeMetadataDTO, error) {
	var metadata = meta.ConvertFromDTO()

	if recipeID == uuid.Nil {
		return nil, fmt.Errorf("recipe id should not be nil")
	}

	metadata.RecipeID = recipeID

	response, err := s.repo.Update(&metadata)
	if err != nil {
		return nil, err
	}

	metadataResponse := response.ConvertToDTO()
	return &metadataResponse, nil
}

func (s *MetadataService) Delete(recipeID uuid.UUID) error {
	if recipeID == uuid.Nil {
		return fmt.Errorf("recipe id should not be nil")
	}

	existingMetadata, err := s.repo.FindSingle(recipeID)
	if err != nil {
		return err
	}

	err = s.repo.Delete(existingMetadata)
	if err != nil {
		return err
	}

	return nil
}

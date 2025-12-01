package services

import (
	appmodel "gitlab.com/dx616b/streamx/internal/model"
	log "gitlab.com/dx616b/streamx/internal/logging"
)

// MovieFilteringPipeline provides movie-specific filtering operations
type MovieFilteringPipeline struct {
	basePipeline *FilteringPipeline
}

// NewMovieFilteringPipeline creates a new movie filtering pipeline
func NewMovieFilteringPipeline(userData PipelineUserDataInterface) *MovieFilteringPipeline {
	return &MovieFilteringPipeline{
		basePipeline: NewFilteringPipeline(userData),
	}
}

// ProcessCachedStreamRecords processes movie torrents with movie-specific validation and filtering
func (mfp *MovieFilteringPipeline) ProcessCachedStreamRecords(
	records []appmodel.CachedStreamRecord,
	options FilteringOptions,
) ([]appmodel.CachedStreamRecord, FilteringResult) {
	log.Debugf("MovieFilteringPipeline: Processing %d movie records", len(records))

	// Safety check: ensure basePipeline is initialized
	if mfp.basePipeline == nil {
		log.Errorf("MovieFilteringPipeline: basePipeline is nil! Pipeline was not properly initialized. Returning empty result.")
		return []appmodel.CachedStreamRecord{}, FilteringResult{
			OriginalCount:        len(records),
			FilteredCount:        0,
			FinalCount:           0,
			AppliedUserFiltering: false,
			AppliedFallback:      false,
		}
	}

	// Ensure contentType is set to movie
	options.ContentType = "movie"

	// Use base pipeline for processing
	// NOTE: Movie pipeline processes ALL records directly (no filtering/skipping like series pipeline)
	return mfp.basePipeline.ProcessCachedStreamRecords(records, options)
}

// SetUserData updates the user data for the pipeline
func (mfp *MovieFilteringPipeline) SetUserData(userData PipelineUserDataInterface) {
	if mfp.basePipeline != nil {
		mfp.basePipeline.SetUserData(userData)
	}
}


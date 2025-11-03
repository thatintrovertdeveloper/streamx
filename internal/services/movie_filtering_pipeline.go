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

	// Ensure contentType is set to movie
	options.ContentType = "movie"

	// Use base pipeline for processing
	return mfp.basePipeline.ProcessCachedStreamRecords(records, options)
}

// SetUserData updates the user data for the pipeline
func (mfp *MovieFilteringPipeline) SetUserData(userData PipelineUserDataInterface) {
	if mfp.basePipeline != nil {
		mfp.basePipeline.SetUserData(userData)
	}
}


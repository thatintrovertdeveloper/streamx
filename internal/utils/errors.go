// Package utils provides utility functions and standardized error handling for the StreamX addon.
// It includes error types, validation helpers, and common utility functions used across the application.
package utils

import (
	"fmt"
	"runtime"
	"strings"
)

// ErrorType represents different types of errors in the system
type ErrorType string

const (
	ErrorTypeConfiguration ErrorType = "configuration"
	ErrorTypeDatabase      ErrorType = "database"
	ErrorTypeNetwork       ErrorType = "network"
	ErrorTypeValidation    ErrorType = "validation"
	ErrorTypeService       ErrorType = "service"
	ErrorTypeUnknown       ErrorType = "unknown"
)

// StreamXError represents a standardized error with context
type StreamXError struct {
	Type      ErrorType `json:"type"`
	Message   string    `json:"message"`
	Details   string    `json:"details,omitempty"`
	Operation string    `json:"operation,omitempty"`
	Source    string    `json:"source,omitempty"`
	Code      int       `json:"code,omitempty"`
	Cause     error     `json:"cause,omitempty"`
}

// Error implements the error interface
func (e *StreamXError) Error() string {
	if e.Details != "" {
		return fmt.Sprintf("[%s] %s: %s", e.Type, e.Message, e.Details)
	}
	return fmt.Sprintf("[%s] %s", e.Type, e.Message)
}

// Unwrap returns the underlying error
func (e *StreamXError) Unwrap() error {
	return e.Cause
}

// NewError creates a new StreamXError
func NewError(errorType ErrorType, message string) *StreamXError {
	return &StreamXError{
		Type:    errorType,
		Message: message,
		Source:  getCallerInfo(),
	}
}

// NewErrorWithDetails creates a new StreamXError with details
func NewErrorWithDetails(errorType ErrorType, message, details string) *StreamXError {
	return &StreamXError{
		Type:    errorType,
		Message: message,
		Details: details,
		Source:  getCallerInfo(),
	}
}

// NewErrorWithCause creates a new StreamXError wrapping an existing error
func NewErrorWithCause(errorType ErrorType, message string, cause error) *StreamXError {
	return &StreamXError{
		Type:    errorType,
		Message: message,
		Cause:   cause,
		Source:  getCallerInfo(),
	}
}

// NewErrorWithOperation creates a new StreamXError with operation context
func NewErrorWithOperation(errorType ErrorType, operation, message string) *StreamXError {
	return &StreamXError{
		Type:      errorType,
		Operation: operation,
		Message:   message,
		Source:    getCallerInfo(),
	}
}

// WithCode adds an error code to the error
func (e *StreamXError) WithCode(code int) *StreamXError {
	e.Code = code
	return e
}

// WithDetails adds details to the error
func (e *StreamXError) WithDetails(details string) *StreamXError {
	e.Details = details
	return e
}

// getCallerInfo returns information about the caller
func getCallerInfo() string {
	_, file, line, ok := runtime.Caller(3) // Skip 3 frames: getCallerInfo -> NewError -> actual caller
	if !ok {
		return "unknown"
	}

	// Extract just the filename
	parts := strings.Split(file, "/")
	filename := parts[len(parts)-1]

	return fmt.Sprintf("%s:%d", filename, line)
}

// IsStreamXError checks if an error is a StreamXError
func IsStreamXError(err error) bool {
	_, ok := err.(*StreamXError)
	return ok
}

// GetErrorType returns the error type if it's a StreamXError
func GetErrorType(err error) ErrorType {
	if streamXErr, ok := err.(*StreamXError); ok {
		return streamXErr.Type
	}
	return ErrorTypeUnknown
}

// WrapError wraps a standard error as a StreamXError
func WrapError(err error, errorType ErrorType, message string) *StreamXError {
	if err == nil {
		return nil
	}

	// If it's already a StreamXError, return as-is
	if streamXErr, ok := err.(*StreamXError); ok {
		return streamXErr
	}

	return NewErrorWithCause(errorType, message, err)
}

// Configuration error helpers
func NewConfigurationError(message string) *StreamXError {
	return NewError(ErrorTypeConfiguration, message)
}

func NewConfigurationErrorWithDetails(message, details string) *StreamXError {
	return NewErrorWithDetails(ErrorTypeConfiguration, message, details)
}

// Database error helpers
func NewDatabaseError(message string) *StreamXError {
	return NewError(ErrorTypeDatabase, message)
}

func NewDatabaseErrorWithCause(message string, cause error) *StreamXError {
	return NewErrorWithCause(ErrorTypeDatabase, message, cause)
}

// Network error helpers
func NewNetworkError(message string) *StreamXError {
	return NewError(ErrorTypeNetwork, message)
}

func NewNetworkErrorWithCause(message string, cause error) *StreamXError {
	return NewErrorWithCause(ErrorTypeNetwork, message, cause)
}

// Validation error helpers
func NewValidationError(message string) *StreamXError {
	return NewError(ErrorTypeValidation, message)
}

func NewValidationErrorWithDetails(message, details string) *StreamXError {
	return NewErrorWithDetails(ErrorTypeValidation, message, details)
}

// Service error helpers
func NewServiceError(operation, message string) *StreamXError {
	return NewErrorWithOperation(ErrorTypeService, operation, message)
}

func NewServiceErrorWithCause(operation, message string, cause error) *StreamXError {
	err := NewErrorWithOperation(ErrorTypeService, operation, message)
	err.Cause = cause
	return err
}

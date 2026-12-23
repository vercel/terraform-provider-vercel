package client

import (
	"encoding/json"
	"errors"
)

// NotFound detects if an error returned by the Vercel API was the result of an entity not existing.
func NotFound(err error) bool {
	var apiErr APIError
	return err != nil && errors.As(err, &apiErr) && apiErr.StatusCode == 404
}

// Forbidden detects if an error returned by the Vercel API was the result of the
// credentials lacking permission for the request.
func Forbidden(err error) bool {
	var apiErr APIError
	return err != nil && errors.As(err, &apiErr) && apiErr.StatusCode == 403
}

// MemberNotFound detects the "member_not_found" error returned when a team
// member cannot be located yet. This is commonly transient immediately after a
// member is invited, while the membership propagates.
func MemberNotFound(err error) bool {
	var apiErr APIError
	return err != nil && errors.As(err, &apiErr) && apiErr.Code == "member_not_found"
}

// OrganizationTeamNotYetVisible reports index lag for a team whose organization
// membership has been confirmed by a point read.
func OrganizationTeamNotYetVisible(err error) bool {
	var apiErr APIError
	return errors.As(err, &apiErr) && apiErr.Code == "organization_team_not_yet_visible"
}

func noContent(err error) bool {
	var apiErr APIError
	return err != nil && errors.As(err, &apiErr) && apiErr.StatusCode == 204
}

func conflictingSharedEnv(err error) bool {
	var apiErr APIError
	return err != nil && errors.As(err, &apiErr) && apiErr.StatusCode == 409 && apiErr.Code == "existing_key_and_target"
}

type EnvConflictError struct {
	Code      string   `json:"code"`
	Message   string   `json:"message"`
	Key       string   `json:"key"`
	EnvVarKey string   `json:"envVarKey"`
	Target    []string `json:"target"`
	GitBranch *string  `json:"gitBranch"`
}

func conflictingEnvVar(e error) (envConflictError EnvConflictError, ok bool, err error) {
	var apiErr APIError
	conflict := e != nil && errors.As(e, &apiErr) && apiErr.StatusCode == 400 && apiErr.Code == "ENV_CONFLICT"
	if !conflict {
		return envConflictError, false, err
	}

	var conflictErr struct {
		Error EnvConflictError `json:"error"`
	}
	_ = json.Unmarshal(apiErr.RawMessage, &conflictErr)
	return conflictErr.Error, true, err
}

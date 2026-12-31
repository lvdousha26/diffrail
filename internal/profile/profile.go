// Package profile stores one optional, account-protected model configuration.
package profile

import "errors"

// Profile is a local record. It must never be serialized as an API response.
type Profile struct {
	ID, BaseURL, Model, Key string `json:"-"`
}

var errUnavailable = errors.New("local model settings unavailable")

package main

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostrakon/api/internal/cli/client"
)

const (
	// authRequirementKey is the command annotation key that declares which
	// auth method a command's server route requires.
	authRequirementKey = "ostra.auth.requirement"
	// authRequirementJWT marks a command whose server route is JWT-only.
	authRequirementJWT = "jwt"
	// authRequirementMessageKey optionally replaces the generic JWT-required
	// message, for commands whose reason is not the default one.
	authRequirementMessageKey = "ostra.auth.requirement.message"
)

// checkJWTAuth returns an error when cmd declares a JWT-only requirement and
// the client resolves API key auth. It is the client-side counterpart of the
// server's RequireJWTOnly middleware: the command fails locally before any
// HTTP request instead of hitting a raw 403.
func checkJWTAuth(cmd *cobra.Command, c *client.Client) error {
	if cmd.Annotations[authRequirementKey] != authRequirementJWT {
		return nil
	}
	err := c.RequireJWT()
	if err != nil && cmd.Annotations[authRequirementMessageKey] != "" {
		return errors.New(cmd.Annotations[authRequirementMessageKey])
	}
	return err
}

package main

import (
	"github.com/spf13/cobra"

	"github.com/hokanosekai/becounted/api/internal/cli/client"
)

const (
	// authRequirementKey is the command annotation key that declares which
	// auth method a command's server route requires.
	authRequirementKey = "bctl.auth.requirement"
	// authRequirementJWT marks a command whose server route is JWT-only.
	authRequirementJWT = "jwt"
)

// checkJWTAuth returns an error when cmd declares a JWT-only requirement and
// the client resolves API key auth. It is the client-side counterpart of the
// server's RequireJWTOnly middleware: the command fails locally before any
// HTTP request instead of hitting a raw 403.
func checkJWTAuth(cmd *cobra.Command, c *client.Client) error {
	if cmd.Annotations[authRequirementKey] != authRequirementJWT {
		return nil
	}
	return c.RequireJWT()
}

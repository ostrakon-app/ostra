package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostra/internal/apiclient"
	"github.com/ostrakon-app/ostra/internal/client"
	"github.com/ostrakon-app/ostra/internal/config"
	"github.com/ostrakon-app/ostra/internal/output"
)

var (
	flagOutput   string
	flagAPIKey   string
	flagEndpoint string
	flagQuiet    bool

	flagAPIKeyFile     string
	flagTimeout        time.Duration
	flagConnectTimeout time.Duration

	// Resolved at pre-run
	cfg        *config.Config
	apiClient  *client.Client
	tokenStore *client.TokenStore
	outFormat  string

	// authResolver and apiKeySource are what the request path authenticates
	// with; auth status reads them so it cannot drift from the real requests.
	authResolver *client.AuthResolver
	apiKeySource string
)

var rootCmd = &cobra.Command{
	Use:   "ostra",
	Short: "Ostrakon CLI: manage triggers, events, and stats",
	Long:  "ostra is the command-line client for Ostrakon event tracking.",
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		// set/unset edit the file only: env, flags and the key file do not
		// apply, and a bad override must not block them.
		// hook has its own configuration and key: resolving ostra's here would
		// let a broken one block it.
		if isConfigWrite(cmd) || cmd == hookCmd {
			return nil
		}

		// Load config
		var err error
		cfg, err = config.Load()
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		if err := cfg.ApplyEnv(); err != nil {
			return err
		}

		// Flag overrides
		if flagEndpoint != "" {
			cfg.Endpoint = flagEndpoint
		}
		if cmd.Flags().Changed("timeout") {
			cfg.Timeout = flagTimeout
		}
		if cmd.Flags().Changed("connect-timeout") {
			cfg.ConnectTimeout = flagConnectTimeout
		}
		if cfg.Timeout < 0 || cfg.ConnectTimeout < 0 {
			return fmt.Errorf("timeouts must not be negative")
		}

		// update talks to the releases only: it needs no API key, no
		// token store and no API client, so a missing or broken key must not
		// block it.
		var apiKey, source string
		if cmd != updateCmd {
			apiKey, source, err = resolveAPIKey()
			if err != nil && cmd.Parent() != configCmd {
				return err
			}
		}

		// Resolve output format: flag > config > TTY detection
		outFormat = output.ResolveFormat(flagOutput, output.IsTTY())
		if cfg.Output != "" && flagOutput == "" {
			outFormat = output.ResolveFormat(cfg.Output, output.IsTTY())
		}

		// Reject csv output on commands that cannot render CSV (no matter the
		// source: --output flag, config, or env), instead of silently falling
		// back to table output.
		if err := checkCSVSupport(cmd, outFormat); err != nil {
			return err
		}

		if cmd == updateCmd {
			return nil
		}

		// There is no default endpoint: a command that talks to the API needs one.
		if cfg.Endpoint == "" && needsEndpoint(cmd) {
			return newExitError(1, "no_endpoint", "no API endpoint configured: pass --endpoint <url>, "+
				"set OSTRA_ENDPOINT, or run `ostra config set endpoint <url>` (e.g. https://host/api/v1)")
		}

		// Setup token store
		tokenStore = client.NewTokenStore(client.DefaultTokenPath())

		// Setup API client with auth
		tokens, _ := tokenStore.Load()
		authResolver = client.NewAuthResolver(apiKey, "", tokens)
		apiKeySource = source
		apiClient = client.New(cfg.Endpoint, authResolver).
			WithTokenStore(tokenStore).
			WithUserAgent(userAgentString()).
			WithTimeouts(cfg.Timeout, cfg.ConnectTimeout)
		api, err = apiclient.NewClient(cfg.Endpoint, apiclient.WithHTTPClient(apiClient))
		if err != nil {
			return fmt.Errorf("api client: %w", err)
		}

		// Fail early when a JWT-only command is invoked with API key auth,
		// instead of sending a request the server would reject with 403.
		if err := checkJWTAuth(cmd, apiClient); err != nil {
			return newExitError(client.MapExitCode(http.StatusForbidden), "forbidden", err.Error())
		}

		return nil
	},
	PersistentPostRun: func(cmd *cobra.Command, args []string) {
		checkAPIVersion(cmd)
	},
	SilenceUsage:  true,
	SilenceErrors: true,
}

func init() {
	rootCmd.PersistentFlags().StringVarP(&flagOutput, "output", "o", "", "Output format: json, table, csv")
	rootCmd.PersistentFlags().StringVar(&flagAPIKey, "api-key", "", "API key for authentication")
	rootCmd.PersistentFlags().StringVar(&flagEndpoint, "endpoint", "", "API endpoint URL")
	rootCmd.PersistentFlags().BoolVarP(&flagQuiet, "quiet", "q", false, "Minimal output")
	rootCmd.PersistentFlags().StringVar(&flagAPIKeyFile, "api-key-file", "", "File holding the API key (keeps it off argv)")
	rootCmd.PersistentFlags().DurationVar(&flagTimeout, "timeout", config.DefaultTimeout, "Request timeout (0 disables)")
	rootCmd.PersistentFlags().DurationVar(&flagConnectTimeout, "connect-timeout", config.DefaultConnectTimeout, "Connect timeout (0 disables)")
}

// needsEndpoint reports whether cmd sends a request to the API. version, help,
// completion, config, docs and the local `logout` work without an endpoint.
func needsEndpoint(cmd *cobra.Command) bool {
	if cmd == logoutCmd {
		return logoutAll
	}
	for c := cmd; c != nil; c = c.Parent() {
		switch c {
		case versionCmd, configCmd, docsCmd:
			return false
		}
		switch c.Name() {
		case "help", "completion":
			if c.HasParent() && !c.Parent().HasParent() {
				return false
			}
		}
	}
	return true
}

// exitError carries a mapped exit code plus the user-facing error code and
// message. main() prints it and exits with the code instead of the generic 1.
type exitError struct {
	code    int
	errCode string
	message string
	// silent: the command already printed its result, only the code is wanted.
	silent bool
}

func (e *exitError) Error() string { return e.message }

// newExitError builds an error carrying the given exit code.
func newExitError(code int, errCode, message string) error {
	return &exitError{code: code, errCode: errCode, message: message}
}

// Where the API key comes from, as reported by auth status.
const (
	keySourceFlag   = "flag"   // --api-key
	keySourceFile   = "file"   // --api-key-file
	keySourceEnv    = "env"    // OSTRA_API_KEY or OSTRA_API_KEY_FILE
	keySourceConfig = "config" // api_key_file or api_key in the config file
)

// resolveAPIKey picks the API key: --api-key, --api-key-file, OSTRA_API_KEY,
// api_key_file (config or OSTRA_API_KEY_FILE), then api_key in the config file.
// It returns the key and its source, or "" when none is set (JWT auth then applies).
func resolveAPIKey() (string, string, error) {
	if flagAPIKey != "" {
		return flagAPIKey, keySourceFlag, nil
	}
	if flagAPIKeyFile != "" {
		key, err := readKeyFile(flagAPIKeyFile)
		return key, keySourceFile, err
	}
	if cfg.APIKey != "" {
		return cfg.APIKey, keySourceEnv, nil
	}
	if cfg.APIKeyFile != "" {
		source := keySourceConfig
		if config.Getenv("API_KEY_FILE") != "" {
			source = keySourceEnv
		}
		key, err := readKeyFile(cfg.APIKeyFile)
		return key, source, err
	}
	if key := strings.TrimSpace(cfg.FileAPIKey); key != "" {
		return key, keySourceConfig, nil
	}
	return "", "", nil
}

func readKeyFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read api key file: %w", err)
	}
	key := strings.TrimSpace(string(data))
	if key == "" {
		return "", fmt.Errorf("api key file %s is empty", path)
	}
	return key, nil
}

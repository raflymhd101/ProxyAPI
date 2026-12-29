// Package main provides the entry point for the CLI Proxy API server.
// This server acts as a proxy that provides OpenAI/Gemini/Claude compatible API interfaces
// for CLI models, allowing CLI models to be used with tools and libraries designed for standard AI APIs.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	configaccess "github.com/router-for-me/CLIProxyAPI/v8/internal/access/config_access"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/api"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/buildinfo"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/cmd"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/githubauth"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/home"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/logging"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/managementasset"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/redisqueue"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/safemode"
	_ "github.com/router-for-me/CLIProxyAPI/v8/internal/translator"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	sdkAuth "github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	log "github.com/sirupsen/logrus"
)

var (
	Version           = "dev"
	Commit            = "none"
	BuildDate         = "unknown"
	DefaultConfigPath = ""
)

// init populates build metadata without starting logger background workers.
func init() {
	buildinfo.Version = Version
	buildinfo.Commit = Commit
	buildinfo.BuildDate = BuildDate
}

func shouldEnableExampleAPIKeySafeMode(cfg *config.Config, commandMode, cloudConfigMissing, homeMode bool) bool {
	if cfg == nil || commandMode || homeMode || cloudConfigMissing {
		return false
	}
	return safemode.HasExampleAPIKeys(cfg.APIKeys)
}

// main is the entry point of the application.
// It parses command-line flags, loads configuration, and starts the appropriate
// service based on the provided flags (login, codex-login, or server mode).
func main() {
	os.Exit(run())
}

func logStartupErrorf(format string, args ...any) {
	if log.StandardLogger().Out != os.Stderr {
		_, _ = fmt.Fprintf(os.Stderr, format+"\n", args...)
	}
	log.Errorf(format, args...)
}

// run finishes deferred cleanup before main applies the process exit status.
func run() (exitStatus int) {
	log.SetOutput(os.Stderr)
	log.SetReportCaller(true)
	log.SetFormatter(&logging.LogFormatter{})

	// Command-line flags to control the application's behavior.
	var codexLogin bool
	var codexDeviceLogin bool
	var claudeLogin bool
	var noBrowser bool
	var oauthCallbackPort int
	var loginProxyURL string
	var antigravityLogin bool
	var kimiLogin bool
	var kimiAILogin bool
	var xaiLogin bool
	var copilotLogin bool
	var devinLogin bool
	var metaLogin bool
	var googleUltraLogin bool
	var vertexImport string
	var vertexImportPrefix string
	var siwcBind string
	var configPath string
	var checkConfig bool
	var password string
	var homeJWT string
	var homeDisableClusterDiscovery bool
	var localModel bool

	// Register native command-line flags before pre-scanning os.Args so bool
	// detection always stays aligned with the real FlagSet definition.
	registerServerFlags(flag.CommandLine, &serverFlagPointers{
		codexLogin:                  &codexLogin,
		codexDeviceLogin:            &codexDeviceLogin,
		claudeLogin:                 &claudeLogin,
		noBrowser:                   &noBrowser,
		oauthCallbackPort:           &oauthCallbackPort,
		loginProxyURL:               &loginProxyURL,
		antigravityLogin:            &antigravityLogin,
		kimiLogin:                   &kimiLogin,
		kimiAILogin:                 &kimiAILogin,
		xaiLogin:                    &xaiLogin,
		copilotLogin:                &copilotLogin,
		devinLogin:                  &devinLogin,
		metaLogin:                   &metaLogin,
		googleUltraLogin:            &googleUltraLogin,
		configPath:                  &configPath,
		checkConfig:                 &checkConfig,
		vertexImport:                &vertexImport,
		vertexImportPrefix:          &vertexImportPrefix,
		siwcBind:                    &siwcBind,
		password:                    &password,
		homeJWT:                     &homeJWT,
		homeDisableClusterDiscovery: &homeDisableClusterDiscovery,
		localModel:                  &localModel,
	})

	// For -check-config JSON requests, keep stdout clean.
	isCheckConfigMode := argvEnablesBoolFlagWithSet(flag.CommandLine, os.Args[1:], "check-config")
	if !isCheckConfigMode {
		fmt.Printf("CLIProxyAPI Version: %s, Commit: %s, BuiltAt: %s\n", buildinfo.Version, buildinfo.Commit, buildinfo.BuildDate)
	}

	flag.CommandLine.Usage = func() {
		out := flag.CommandLine.Output()
		_, _ = fmt.Fprintf(out, "Usage of %s\n", os.Args[0])
		flag.CommandLine.VisitAll(func(f *flag.Flag) {
			if f.Name == "password" {
				return
			}
			s := fmt.Sprintf("  -%s", f.Name)
			name, unquoteUsage := flag.UnquoteUsage(f)
			if name != "" {
				s += " " + name
			}
			if len(s) <= 4 {
				s += "	"
			} else {
				s += "\n    "
			}
			if unquoteUsage != "" {
				s += unquoteUsage
			}
			if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "0" {
				s += fmt.Sprintf(" (default %s)", f.DefValue)
			}
			_, _ = fmt.Fprint(out, s+"\n")
		})
	}

	// Parse the command-line flags.
	flag.Parse()

	if checkConfig {
		return cmd.DoCheckConfig(configPath)
	}

	// Initialize Gin log pipe writers only for non-preflight execution modes.
	logging.SetupBaseLogger()
	log.SetOutput(os.Stderr)

	// Core application variables.
	var err error
	var cfg *config.Config
	var isCloudDeploy bool
	var configLoadedFromHome bool
	var homeClient *home.Client

	wd, err := os.Getwd()
	if err != nil {
		log.Errorf("failed to get working directory: %v", err)
		return 1
	}

	// Load environment variables from .env if present.
	if errLoad := godotenv.Load(filepath.Join(wd, ".env")); errLoad != nil {
		if !errors.Is(errLoad, os.ErrNotExist) {
			log.WithError(errLoad).Warn("failed to load .env file")
		}
	}

	lookupEnv := func(keys ...string) (string, bool) {
		for _, key := range keys {
			if value, ok := os.LookupEnv(key); ok {
				if trimmed := strings.TrimSpace(value); trimmed != "" {
					return trimmed, true
				}
			}
		}
		return "", false
	}

	if strings.TrimSpace(homeJWT) == "" {
		if v, ok := lookupEnv("HOME_JWT", "home_jwt"); ok {
			homeJWT = v
		}
	}

	// Check for cloud deploy mode only on first execution
	// Read env var name in uppercase: DEPLOY
	deployEnv := os.Getenv("DEPLOY")
	if deployEnv == "cloud" {
		isCloudDeploy = true
	}

	// Determine and load the configuration file.
	var configFilePath string
	if strings.TrimSpace(homeJWT) != "" {
		configLoadedFromHome = true
		ctxHome, cancelHome := context.WithTimeout(context.Background(), 30*time.Second)
		homeCfg, errHomeCfg := home.ConfigFromJWT(ctxHome, homeJWT)
		cancelHome()
		if errHomeCfg != nil {
			log.Errorf("invalid -home-jwt: %v", errHomeCfg)
			return 1
		}
		if homeDisableClusterDiscovery {
			homeCfg.DisableClusterDiscovery = true
		}
		homeClient = home.New(homeCfg)
		defer func() {
			if homeClient != nil {
				homeClient.Close()
			}
		}()

		ctxHomeConfig, cancelHomeConfig := context.WithTimeout(context.Background(), 30*time.Second)
		raw, errGetConfig := homeClient.GetConfig(ctxHomeConfig)
		cancelHomeConfig()
		if errGetConfig != nil {
			log.Errorf("failed to fetch config from home: %v", errGetConfig)
			return 1
		}

		parsed, errParseConfig := config.ParseConfigBytes(raw)
		if errParseConfig != nil {
			log.Errorf("failed to parse config payload from home: %v", errParseConfig)
			return 1
		}
		if parsed == nil {
			parsed = &config.Config{}
		}
		parsed.Home = homeCfg
		parsed.Port = config.NormalizeHomePort(parsed.Port)
		parsed.UsageStatisticsEnabled = true
		cfg = parsed

		// Keep a non-empty config path for downstream components (log paths, management assets, etc),
		// but do not require the file to exist when loading config from home.
		if strings.TrimSpace(configPath) != "" {
			configFilePath = configPath
		} else {
			configFilePath = filepath.Join(wd, "config.yaml")
		}

	} else if configPath != "" {
		configFilePath = configPath
		cfg, err = config.LoadConfigOptional(configPath, isCloudDeploy)
	} else {
		wd, err = os.Getwd()
		if err != nil {
			log.Errorf("failed to get working directory: %v", err)
			return 1
		}
		configFilePath = filepath.Join(wd, "config.yaml")
		cfg, err = config.LoadConfigOptional(configFilePath, isCloudDeploy)
	}
	if err != nil {
		log.Errorf("failed to load config: %v", err)
		return 1
	}
	if cfg == nil {
		cfg = &config.Config{}
	}

	var configFileExists bool
	if isCloudDeploy {
		configFileExists = cfg.Port != 0 && (configLoadedFromHome || cfg.SourceHash != "")
		if configFileExists {
			log.Info("Cloud deploy mode: Configuration detected; starting service")
		} else {
			log.Info("Cloud deploy mode: Standing by for valid configuration")
		}
	}
	redisqueue.SetUsageStatisticsEnabled(cfg.UsageStatisticsEnabled)
	redisqueue.SetRetentionSeconds(cfg.RedisUsageQueueRetentionSeconds)
	coreauth.SetQuotaCooldownDisabled(cfg.DisableCooling)
	coreauth.SetTransientErrorCooldownSeconds(cfg.TransientErrorCooldownSeconds)

	if err = logging.ConfigureLogOutput(cfg); err != nil {
		log.Errorf("failed to configure log output: %v", err)
		return 1
	}

	log.Infof("CLIProxyAPI Version: %s, Commit: %s, BuiltAt: %s", buildinfo.Version, buildinfo.Commit, buildinfo.BuildDate)

	// Set the log level based on the configuration.
	util.SetLogLevel(cfg)

	if resolvedAuthDir, errResolveAuthDir := util.ResolveAuthDir(cfg.AuthDir); errResolveAuthDir != nil {
		logStartupErrorf("failed to resolve auth directory: %v", errResolveAuthDir)
		return 1
	} else {
		cfg.AuthDir = resolvedAuthDir
	}
	githubauth.SetToken(cfg.GitHubToken)
	managementasset.SetCurrentConfig(cfg)

	// Create login options to be used in authentication flows.
	options := &cmd.LoginOptions{
		NoBrowser:    noBrowser,
		CallbackPort: oauthCallbackPort,
		ProxyURL:     loginProxyURL,
	}

	commandMode := vertexImport != "" || siwcBind != "" || antigravityLogin || codexLogin || codexDeviceLogin || claudeLogin || kimiLogin || kimiAILogin || xaiLogin || copilotLogin || devinLogin || metaLogin || googleUltraLogin
	cloudConfigMissing := isCloudDeploy && !configFileExists
	homeMode := configLoadedFromHome || (cfg != nil && cfg.Home.Enabled)
	exampleAPIKeySafeMode := shouldEnableExampleAPIKeySafeMode(cfg, commandMode, cloudConfigMissing, homeMode)
	serverOptions := []api.ServerOption(nil)
	if exampleAPIKeySafeMode {
		matches := safemode.ExampleAPIKeys(cfg.APIKeys)
		log.WithField("api_keys", strings.Join(matches, ",")).Error("unsafe example API key configured; proxy API endpoints disabled until api-keys is updated")
		serverOptions = append(serverOptions, api.WithExampleAPIKeySafeMode())
	}

	// Register the shared token store once so all components use the same persistence backend.
	sdkAuth.RegisterTokenStore(sdkAuth.NewFileTokenStore())

	// Register built-in access providers before constructing services.
	configaccess.Register(&cfg.SDKConfig)
	if homeClient != nil {
		// The bootstrap client is not owned by the runtime service. Close it once
		// startup no longer needs it so it cannot retain an idle RESP connection.
		homeClient.Close()
		homeClient = nil
	}

	// Handle different command modes based on the provided flags.

	if vertexImport != "" {
		// Handle Vertex service account import
		cmd.DoVertexImport(cfg, vertexImport, vertexImportPrefix)
	} else if siwcBind != "" {
		// Handle Sign in with ChatGPT (SIWC) credential binding
		cmd.DoSIWCBind(cfg, siwcBind, options)
	} else if antigravityLogin {
		// Handle Antigravity login
		cmd.DoAntigravityLogin(cfg, options)
	} else if codexLogin {
		// Handle Codex login
		cmd.DoCodexLogin(cfg, options)
	} else if codexDeviceLogin {
		// Handle Codex device-code login
		cmd.DoCodexDeviceLogin(cfg, options)
	} else if claudeLogin {
		// Handle Claude login
		cmd.DoClaudeLogin(cfg, options)
	} else if kimiLogin {
		cmd.DoKimiLogin(cfg, options)
	} else if kimiAILogin {
		cmd.DoKimiAILogin(cfg, options)
	} else if xaiLogin {
		cmd.DoXAILogin(cfg, options)
	} else if copilotLogin {
		cmd.DoCopilotLogin(cfg, options)
	} else if devinLogin {
		cmd.DoDevinLogin(cfg, options)
	} else if metaLogin {
		cmd.DoMetaLogin(cfg, options)
	} else if googleUltraLogin {
		cmd.DoGoogleUltraLogin(cfg, options)
	} else {
		// In cloud deploy mode without config file, just wait for shutdown signals
		if isCloudDeploy && !configFileExists {
			// No config file available, just wait for shutdown
			cmd.WaitForCloudDeploy()
			return 0
		}
		if localModel {
			log.Info("Local model mode: using embedded catalogs unless an explicit catalog source is configured")
		}
		// Start the main proxy service
		managementasset.StartAutoUpdater(context.Background(), configFilePath)
		registry.SetLocalModelCatalogs(localModel)
		if errStart := cmd.StartService(cfg, configFilePath, password, serverOptions...); errStart != nil {
			if log.StandardLogger().Out != os.Stderr {
				_, _ = fmt.Fprintf(os.Stderr, "proxy service error: %v\n", errStart)
			}
			return 1
		}
	}
	return 0
}

type serverFlagPointers struct {
	codexLogin                  *bool
	codexDeviceLogin            *bool
	claudeLogin                 *bool
	noBrowser                   *bool
	oauthCallbackPort           *int
	loginProxyURL               *string
	antigravityLogin            *bool
	kimiLogin                   *bool
	kimiAILogin                 *bool
	xaiLogin                    *bool
	copilotLogin                *bool
	devinLogin                  *bool
	metaLogin                   *bool
	googleUltraLogin            *bool
	configPath                  *string
	checkConfig                 *bool
	vertexImport                *string
	vertexImportPrefix          *string
	siwcBind                    *string
	password                    *string
	homeJWT                     *string
	homeDisableClusterDiscovery *bool
	localModel                  *bool
}

func newDiscardServerFlagPointers() *serverFlagPointers {
	return &serverFlagPointers{
		codexLogin:                  new(bool),
		codexDeviceLogin:            new(bool),
		claudeLogin:                 new(bool),
		noBrowser:                   new(bool),
		oauthCallbackPort:           new(int),
		loginProxyURL:               new(string),
		antigravityLogin:            new(bool),
		kimiLogin:                   new(bool),
		kimiAILogin:                 new(bool),
		xaiLogin:                    new(bool),
		copilotLogin:                new(bool),
		devinLogin:                  new(bool),
		metaLogin:                   new(bool),
		googleUltraLogin:            new(bool),
		configPath:                  new(string),
		checkConfig:                 new(bool),
		vertexImport:                new(string),
		vertexImportPrefix:          new(string),
		siwcBind:                    new(string),
		password:                    new(string),
		homeJWT:                     new(string),
		homeDisableClusterDiscovery: new(bool),
		localModel:                  new(bool),
	}
}

func registerServerFlags(fs *flag.FlagSet, opts *serverFlagPointers) {
	fs.BoolVar(opts.codexLogin, "codex-login", false, "Login to Codex using OAuth")
	fs.BoolVar(opts.codexDeviceLogin, "codex-device-login", false, "Login to Codex using device code flow")
	fs.BoolVar(opts.claudeLogin, "claude-login", false, "Login to Claude using OAuth")
	fs.BoolVar(opts.noBrowser, "no-browser", false, "Don't open browser automatically for OAuth")
	fs.IntVar(opts.oauthCallbackPort, "oauth-callback-port", 0, "Override OAuth callback port (defaults to provider-specific port)")
	fs.StringVar(opts.loginProxyURL, "login-proxy", "", "Proxy URL used for the OAuth login flow and saved as the new credential's proxy_url (http, https, socks5, socks5h)")
	fs.BoolVar(opts.antigravityLogin, "antigravity-login", false, "Login to Antigravity using OAuth")
	fs.BoolVar(opts.kimiLogin, "kimi-login", false, "Login to Kimi (.com) using OAuth")
	fs.BoolVar(opts.kimiAILogin, "kimi-ai-login", false, "Login to Kimi.ai using OAuth")
	fs.BoolVar(opts.xaiLogin, "xai-login", false, "Login to xAI using OAuth")
	fs.BoolVar(opts.copilotLogin, "copilot-login", false, "Login to Copilot using device OAuth")
	fs.BoolVar(opts.devinLogin, "devin-login", false, "Login to Devin using OAuth")
	fs.BoolVar(opts.metaLogin, "meta-login", false, "Login to Meta using OAuth")
	fs.BoolVar(opts.googleUltraLogin, "google-ultra-login", false, "Login to Google AI Ultra using OAuth")
	fs.StringVar(opts.configPath, "config", DefaultConfigPath, "Configure File Path")
	fs.BoolVar(opts.checkConfig, "check-config", false, "Validate the configuration file in read-only mode, emit a JSON report, and exit")
	fs.StringVar(opts.vertexImport, "vertex-import", "", "Import Vertex service account key JSON file")
	fs.StringVar(opts.vertexImportPrefix, "vertex-import-prefix", "", "Prefix for Vertex model namespacing (use with -vertex-import)")
	fs.StringVar(opts.siwcBind, "siwc-bind", "", "Bind Sign in with ChatGPT (SIWC) credentials to a Codex credential file")
	fs.StringVar(opts.password, "password", "", "")
	fs.StringVar(opts.homeJWT, "home-jwt", "", "Home control plane JWT for mTLS certificate bootstrap and connection")
	fs.BoolVar(opts.homeDisableClusterDiscovery, "home-disable-cluster-discovery", false, "Disable Home CLUSTER NODES discovery and keep using the configured -home-jwt address")
	fs.BoolVar(opts.localModel, "local-model", false, "Use embedded model catalogs unless models.catalog, models.codex-catalog, or models.devin-catalog explicitly overrides the source")
}

func argvEnablesBoolFlag(args []string, name string) bool {
	fs := flag.NewFlagSet("cli-proxy-api", flag.ContinueOnError)
	registerServerFlags(fs, newDiscardServerFlagPointers())
	return argvEnablesBoolFlagWithSet(fs, args, name)
}

func argvEnablesBoolFlagWithSet(fs *flag.FlagSet, args []string, name string) bool {
	enabled := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			break
		}
		flagName, value, hasValue := splitArgvFlag(arg)
		if flagName == name {
			if !hasValue {
				enabled = true
			} else if parsed, errParse := strconv.ParseBool(value); errParse == nil {
				enabled = parsed
			}
		}
		if !hasValue && flagSetFlagConsumesValue(fs, flagName) {
			if i+1 < len(args) && args[i+1] != "--" {
				i++
			}
		}
	}
	return enabled
}

func flagSetFlagConsumesValue(fs *flag.FlagSet, name string) bool {
	if name == "" {
		return false
	}
	if fs != nil {
		if registered := fs.Lookup(name); registered != nil {
			if boolFlag, ok := registered.Value.(interface{ IsBoolFlag() bool }); ok && boolFlag.IsBoolFlag() {
				return false
			}
			return true
		}
	}
	return true
}

func splitArgvFlag(arg string) (name, value string, hasValue bool) {
	if !strings.HasPrefix(arg, "-") {
		return "", "", false
	}
	arg = strings.TrimPrefix(arg, "-")
	arg = strings.TrimPrefix(arg, "-")
	name, value, hasValue = strings.Cut(arg, "=")
	return name, value, hasValue
}

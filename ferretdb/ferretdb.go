// Copyright 2021 FerretDB Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package ferretdb provides embeddable FerretDB implementation.
//
// See [`build/version` package documentation]
// for information about Go build tags that affect this package.
//
// See [telemetry documentation] for basic anonymous usage data we collect.
// You can set [Config]'s Telemetry field to disable or explicitly enable it.
//
// [`build/version` package documentation]: https://pkg.go.dev/github.com/FerretDB/FerretDB/v2/build/version
// [telemetry documentation]: https://docs.ferretdb.io/telemetry/
package ferretdb

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/FerretDB/FerretDB/v2/build/version"
	"github.com/FerretDB/FerretDB/v2/internal/handler/middleware"
	"github.com/FerretDB/FerretDB/v2/internal/util/logging"
	"github.com/FerretDB/FerretDB/v2/internal/util/securetransport"
	"github.com/FerretDB/FerretDB/v2/internal/util/setup"
	"github.com/FerretDB/FerretDB/v2/internal/util/state"
	"github.com/FerretDB/FerretDB/v2/internal/util/telemetry"
)

// Keep structure and order of Config in sync with the main package and documentation.
// Avoid breaking changes.

// Config represents FerretDB configuration.
type Config struct {
	// PostgreSQL URL. Required.
	PostgreSQLURL string

	// Listen TCP address for MongoDB protocol.
	// If empty, TCP listener is disabled.
	ListenAddr string

	// Enable MongoDB client authentication. Defaults to false.
	Auth bool

	// Listen for TLS-protected MongoDB connections.
	// If empty, the TLS listener is disabled.
	TLSAddr string

	// TLS certificate and private key for the MongoDB listener.
	TLSCertFile string
	TLSKeyFile  string

	// Optional client certificate authority for the MongoDB TLS listener.
	TLSCAFile string

	// Require authenticated MongoDB TLS and verified PostgreSQL TLS.
	RequireSecureTransport bool

	// Restrict application users to this database. Requires RequireSecureTransport.
	ApplicationDatabase string

	// State directory. Required.
	StateDir string

	// Defaults to [slog.LevelError].
	LogLevel slog.Leveler

	// Defaults to [io.Discard], effectively disabling logging.
	LogOutput io.Writer

	// Defaults to undecided.
	// Set to `true` to enable telemetry, `false` to disable it.
	// See https://docs.ferretdb.io/telemetry/.
	Telemetry *bool
}

// FerretDB represents an instance of embedded FerretDB implementation.
type FerretDB struct {
	tr  *telemetry.Reporter
	res *setup.SetupResult
}

// New creates a new instance of embedded FerretDB implementation.
func New(config *Config) (*FerretDB, error) {
	if config.ApplicationDatabase != "" && !config.RequireSecureTransport {
		return nil, fmt.Errorf("application database authorization requires secure transport")
	}

	if config.RequireSecureTransport {
		if !config.Auth {
			return nil, fmt.Errorf("authentication must be enabled")
		}

		if config.ListenAddr != "" {
			return nil, fmt.Errorf("the plaintext MongoDB listener must be disabled")
		}

		if config.TLSAddr == "" || config.TLSCertFile == "" || config.TLSKeyFile == "" {
			return nil, fmt.Errorf("TLS address, certificate, and key are required")
		}

		if err := securetransport.ValidatePostgreSQLTLS(config.PostgreSQLURL); err != nil {
			return nil, err
		}
	}

	version.Get().Package = "embedded"

	stateProvider, err := state.NewProviderDir(config.StateDir)
	if err != nil {
		return nil, fmt.Errorf("failed to set up state provider: %w", err)
	}

	// Note that the current implementation requires `*logging.Handler` in the `getLog` command implementation.
	// TODO https://github.com/FerretDB/FerretDB/issues/4750

	logLevel := config.LogLevel
	if logLevel == nil {
		logLevel = slog.LevelError
	}

	logOutput := config.LogOutput
	if logOutput == nil {
		logOutput = io.Discard
	}

	lOpts := &logging.NewHandlerOpts{
		Base:       "console",
		Level:      logLevel,
		SkipChecks: true,
	}
	logger := logging.WithName(logging.Logger(logOutput, lOpts, ""), "ferretdb")

	mm := middleware.NewMetrics()

	tr, err := telemetry.NewReporter(&telemetry.NewReporterOpts{
		URL:            "https://beacon.ferretdb.com/",
		Dir:            config.StateDir,
		F:              telemetry.NewFlag(config.Telemetry),
		DNT:            os.Getenv("DO_NOT_TRACK"),
		ExecName:       os.Args[0],
		P:              stateProvider,
		Metrics:        mm,
		L:              logging.WithName(logger, "telemetry"),
		UndecidedDelay: time.Hour,
		ReportInterval: 24 * time.Hour,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create telemetry reporter: %w", err)
	}

	//exhaustruct:enforce
	res := setup.Setup(context.TODO(), &setup.SetupOpts{
		Logger:        logger,
		StateProvider: stateProvider,
		Metrics:       mm,

		PostgreSQLURL:          config.PostgreSQLURL,
		Auth:                   config.Auth,
		ApplicationDatabase:    config.ApplicationDatabase,
		ReplSetName:            "",
		SessionCleanupInterval: 0,

		ProxyAddr:        "",
		ProxyTLSCertFile: "",
		ProxyTLSKeyFile:  "",
		ProxyTLSCAFile:   "",

		TCPAddr:        config.ListenAddr,
		UnixAddr:       "",
		TLSAddr:        config.TLSAddr,
		TLSCertFile:    config.TLSCertFile,
		TLSKeyFile:     config.TLSKeyFile,
		TLSCAFile:      config.TLSCAFile,
		Mode:           middleware.NormalMode,
		TestRecordsDir: "",

		DataAPIAddr: "",

		MCPAddr: "",
	})
	if res == nil {
		return nil, fmt.Errorf("failed to create FerretDB")
	}

	return &FerretDB{
		tr:  tr,
		res: res,
	}, nil
}

// Run runs FerretDB until ctx is canceled.
//
// When this method returns, all listeners, all client connections, and all PostgreSQL connections are closed.
//
// It is required to run this method in order to initialize listeners with their respective IP addresses and ports.
// Calling [*FerretDB.MongoDBURI] before calling this method will result in a deadlock.
func (f *FerretDB) Run(ctx context.Context) {
	var wg sync.WaitGroup

	wg.Add(1)

	go func() {
		defer wg.Done()
		f.tr.Run(ctx)
	}()

	wg.Add(1)

	go func() {
		defer wg.Done()
		f.res.Run(ctx)
	}()

	wg.Wait()
}

// MongoDBURI returns MongoDB URI for this FerretDB instance.
func (f *FerretDB) MongoDBURI() string {
	addr := f.res.WireListener.TCPAddr()
	var query string

	if tlsAddr := f.res.WireListener.TLSAddr(); tlsAddr != nil {
		addr = tlsAddr
		query = "tls=true"
	}

	u := &url.URL{
		Scheme:   "mongodb",
		Host:     addr.String(),
		Path:     "/",
		RawQuery: query,
	}

	return u.String()
}

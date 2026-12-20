package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"sync"

	"github.com/nojyerac/go-lib/audit"
	"github.com/nojyerac/go-lib/auth"
	libdb "github.com/nojyerac/go-lib/db"
	"github.com/nojyerac/go-lib/health"
	"github.com/nojyerac/go-lib/log"
	"github.com/nojyerac/go-lib/metrics"
	"github.com/nojyerac/go-lib/tracing"
	"github.com/nojyerac/go-lib/transport"
	"github.com/nojyerac/go-lib/transport/grpc"
	libhttp "github.com/nojyerac/go-lib/transport/http"
	"github.com/nojyerac/go-lib/version"

	"github.com/nojyerac/semaphore/config"
	"github.com/nojyerac/semaphore/data"
	"github.com/nojyerac/semaphore/data/db"
	"github.com/nojyerac/semaphore/data/engine"
	"github.com/nojyerac/semaphore/security"
	"github.com/nojyerac/semaphore/transport/http"
	"github.com/nojyerac/semaphore/transport/rpc"
)

//nolint:funlen // main orchestrates process bootstrap and shutdown wiring in one place.
func main() {
	// Initialize configuration
	v := version.GetVersion()

	if err := config.InitAndValidate(); err != nil {
		panic(err)
	}

	// Setup shutdown signal handling
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt)
	ctx, cancel := context.WithCancel(context.Background())

	// Initialize telemetry
	logger := log.NewLogger(config.LogConfig).WithField("service", v.Name)
	log.SetDefaultCtxLogger(logger)
	ctx = log.WithLogger(ctx, logger)

	tp, traceExp := tracing.NewTracerProvider(config.TraceConfig)
	tracing.SetGlobal(tp)

	mp, metricHandler, err := metrics.NewMetricProvider()
	if err != nil {
		logger.WithError(err).Panic("failed to create meter provider")
	}
	metrics.SetGlobal(mp)

	checker := health.NewChecker(config.HealthConfig)

	// Initialize data sources
	database := libdb.NewDatabase(
		config.DBConfig,
		libdb.WithLogger(logger),
		libdb.WithHealthChecker(checker),
	)
	if err := database.Open(ctx); err != nil {
		logger.WithError(err).Panic("failed to connect to database")
	}
	auditLogger, err := audit.NewAuditLogger(config.AuditConfig)
	if err != nil {
		logger.WithError(err).Panic("failed to create audit logger")
	}

	source, err := db.NewDataSource(ctx, database, db.WithAuditLogger(auditLogger))
	if err != nil {
		logger.WithError(err).Panic("failed to create data source")
	}

	dataEngine, err := data.NewMeteredDataEngine(source, engine.NewEngine(source))
	if err != nil {
		logger.WithError(err).Panic("failed to create metered data engine")
	}
	validator := auth.NewValidator(config.AuthConfig)

	// Initialize transports
	httpServer := libhttp.NewServer(
		config.HTTPConfig,
		libhttp.WithLogger(logger),
		libhttp.WithHealthChecker(checker),
		libhttp.WithMetricsHandler(metricHandler),
		libhttp.WithAuthMiddleware(validator, security.HTTPPolicyMap()),
	)
	http.RegisterRoutes(dataEngine, httpServer)

	grpc.SetLogger(logger)
	grpcServer := grpc.NewServer(
		rpc.RegisterServices(dataEngine),
		grpc.AuthServerOptions(validator, security.GRPCPolicyMap())...,
	)

	trans, err := transport.NewServer(
		config.TransConfig,
		transport.WithHTTP(httpServer),
		transport.WithGRPC(grpcServer),
	)
	if err != nil {
		logger.WithError(err).Panic("failed to initialize transport")
	}

	// Start everything and wait for shutdown signal
	wg := new(sync.WaitGroup)

	// Start blocks until ctx is canceled, then flushes spans and closes the
	// exporter. It returns ctx.Err() on a clean cancel, or an error when the
	// exporter cannot start (for example, an unopenable trace file).
	traceErr := make(chan error, 1)
	go func() {
		traceErr <- traceExp.Start(ctx)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := checker.Start(ctx); err != nil && err != context.Canceled {
			logger.WithError(err).Panic("health checker failed")
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := trans.Start(ctx); err != nil {
			logger.WithError(err).Panic("transport failed")
		}
	}()

	logger.Info("starting")
	select {
	case <-sigChan:
	case err := <-traceErr:
		// Start returns only on cancel or failure, so any return before a signal
		// means the tracing exporter could not run: fail the process.
		logger.WithError(err).Panic("tracing exporter failed")
	}
	cancel()
	logger.Info("stopping")
	wg.Wait()
	// Cancel stops the tracer lifecycle; Start flushes spans (bounded by go-lib's
	// flush timeout) and closes the exporter before it returns. Wait for that so
	// the final spans are exported before exit. A context.Canceled return is the
	// expected clean stop.
	if err := <-traceErr; err != nil && !errors.Is(err, context.Canceled) {
		logger.WithError(err).Error("tracing exporter did not stop cleanly")
	}
	logger.Info("stopped")
}

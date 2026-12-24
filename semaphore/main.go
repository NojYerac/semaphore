package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"sync"
	"syscall"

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
	"github.com/sirupsen/logrus"

	"github.com/nojyerac/semaphore/config"
	"github.com/nojyerac/semaphore/data"
	"github.com/nojyerac/semaphore/data/db"
	"github.com/nojyerac/semaphore/data/engine"
	"github.com/nojyerac/semaphore/security"
	"github.com/nojyerac/semaphore/transport/http"
	"github.com/nojyerac/semaphore/transport/rpc"
)

type starter interface {
	Start(context.Context) error
}

// startServices runs the trace exporter, health checker and transport, each in
// its own goroutine. Canceling ctx stops the health checker and transport. The
// returned function waits for them, then stops the trace exporter and waits for
// its final flush. The exporter must not share ctx: go-lib shuts the tracer
// provider down as soon as the exporter's context is done, which would drop the
// spans of requests that finish while the transport drains.
func startServices(
	ctx context.Context, logger logrus.FieldLogger, traceExp, checker, trans starter,
) (wait func()) {
	traceCtx, stopTracing := context.WithCancel(context.WithoutCancel(ctx))
	traceWG := new(sync.WaitGroup)
	traceWG.Add(1)
	go func() {
		defer traceWG.Done()
		if err := traceExp.Start(traceCtx); err != nil && !errors.Is(err, context.Canceled) {
			logger.WithError(err).Panic("tracing exporter failed")
		}
	}()

	wg := new(sync.WaitGroup)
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

	return func() {
		wg.Wait()
		stopTracing()
		traceWG.Wait()
	}
}

// notifyShutdown relays the signals that stop the service to c: SIGINT from a
// terminal, and SIGTERM from docker stop and other process supervisors.
func notifyShutdown(c chan<- os.Signal) {
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
}

//nolint:funlen // main orchestrates process bootstrap and shutdown wiring in one place.
func main() {
	// Initialize configuration
	v := version.GetVersion()

	if err := config.InitAndValidate(); err != nil {
		panic(err)
	}

	// Setup shutdown signal handling
	sigChan := make(chan os.Signal, 1)
	notifyShutdown(sigChan)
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
	wait := startServices(ctx, logger, traceExp, checker, trans)

	logger.Info("starting")
	<-sigChan
	cancel()
	logger.Info("stopping")
	wait()
	logger.Info("stopped")
}

package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nojyerac/go-lib/tracing"
	"github.com/nojyerac/go-lib/transport"
	libhttp "github.com/nojyerac/go-lib/transport/http"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/sirupsen/logrus"
)

// observedStarter closes stopped when the wrapped Start returns.
type observedStarter struct {
	starter
	stopped chan struct{}
}

func (s *observedStarter) Start(ctx context.Context) error {
	defer close(s.stopped)
	return s.starter.Start(ctx)
}

var _ = Describe("startServices", func() {
	It("exports the span of a request that is in flight at shutdown", func(specCtx SpecContext) {
		traceFile := filepath.Join(GinkgoT().TempDir(), "traces.json")
		tp, exporter := tracing.NewTracerProvider(&tracing.Configuration{
			ExporterType: "file",
			FilePath:     traceFile,
		})
		traceExp := &observedStarter{starter: exporter, stopped: make(chan struct{})}
		// The noop starter only waits for its context, which is all the health
		// checker needs to do here.
		_, checker := tracing.NewTracerProvider(&tracing.Configuration{ExporterType: "noop"})

		inFlight := make(chan struct{})
		release := make(chan struct{})
		releaseOnce := sync.OnceFunc(func() { close(release) })
		logger := logrus.New()
		logger.SetOutput(GinkgoWriter)
		httpServer := libhttp.NewServer(&libhttp.Configuration{}, libhttp.WithLogger(logger))
		httpServer.HandleFunc("GET /slow", func(_ http.ResponseWriter, r *http.Request) {
			_, span := tp.Tracer("test").Start(r.Context(), "slow.request")
			defer span.End()
			close(inFlight)
			<-release
		})
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		Expect(err).NotTo(HaveOccurred())
		trans, err := transport.NewServer(
			&transport.Configuration{NoTLS: true, Hostname: "127.0.0.1", Port: "0"},
			transport.WithHTTP(httpServer),
			transport.WithListener(listener),
		)
		Expect(err).NotTo(HaveOccurred())

		ctx, cancel := context.WithCancel(specCtx)
		DeferCleanup(cancel)
		DeferCleanup(releaseOnce)
		wait := startServices(ctx, logger, traceExp, checker, trans)

		status := make(chan int, 1)
		go func() {
			defer GinkgoRecover()
			url := "http://" + listener.Addr().String() + "/api/slow"
			req, err := http.NewRequestWithContext(specCtx, http.MethodGet, url, http.NoBody)
			Expect(err).NotTo(HaveOccurred())
			resp, err := http.DefaultClient.Do(req)
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.Body.Close()).To(Succeed())
			status <- resp.StatusCode
		}()
		Eventually(inFlight).Should(BeClosed())

		cancel()
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			wait()
		}()
		Consistently(traceExp.stopped, 200*time.Millisecond).ShouldNot(BeClosed())

		releaseOnce()
		Eventually(status).Should(Receive(Equal(http.StatusOK)))
		Eventually(stopped).Should(BeClosed())
		Expect(traceExp.stopped).To(BeClosed())
		Expect(os.ReadFile(traceFile)).To(ContainSubstring("slow.request"))
	}, SpecTimeout(30*time.Second))
})

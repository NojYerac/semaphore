package security_test

import (
	"net/http"
	"strings"

	"github.com/nojyerac/go-lib/authz"
	libgrpc "github.com/nojyerac/go-lib/transport/grpc"
	libhttp "github.com/nojyerac/go-lib/transport/http"
	mockdata "github.com/nojyerac/semaphore/mocks/data"
	"github.com/nojyerac/semaphore/security"
	transporthttp "github.com/nojyerac/semaphore/transport/http"
	"github.com/nojyerac/semaphore/transport/rpc"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// routeRecorder records the operations RegisterRoutes adds to the server.
type routeRecorder struct {
	libhttp.Server
	routes []string
}

func (r *routeRecorder) HandleFunc(pattern string, _ func(http.ResponseWriter, *http.Request)) {
	method, path, ok := strings.Cut(pattern, " ")
	Expect(ok).To(BeTrue(), "route %q has no method", pattern)
	// go-lib serves registered routes below /api.
	r.routes = append(r.routes, authz.HTTPOperation(method, "/api"+path))
}

func (r *routeRecorder) Handle(pattern string, _ http.Handler) {
	r.HandleFunc(pattern, nil)
}

var _ = Describe("Policy coverage", func() {
	It("covers every registered HTTP route", func() {
		recorder := &routeRecorder{}
		transporthttp.RegisterRoutes(&mockdata.MockDataEngine{}, recorder)

		Expect(recorder.routes).NotTo(BeEmpty())
		Expect(security.HTTPPolicyMap().VerifyCoverage(recorder.routes...)).To(Succeed())
	})

	It("covers every registered gRPC method", func() {
		server := libgrpc.NewServer(rpc.RegisterServices(&mockdata.MockDataEngine{}))

		var methods []string
		for service, info := range server.GetServiceInfo() {
			for _, method := range info.Methods {
				methods = append(methods, authz.GRPCOperation("/"+service+"/"+method.Name))
			}
		}

		Expect(methods).NotTo(BeEmpty())
		Expect(security.GRPCPolicyMap().VerifyCoverage(methods...)).To(Succeed())
	})
})

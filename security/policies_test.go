package security_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/nojyerac/go-lib/auth"
	"github.com/nojyerac/go-lib/authz"
	"github.com/nojyerac/go-lib/log"
	libgrpc "github.com/nojyerac/go-lib/transport/grpc"
	libhttp "github.com/nojyerac/go-lib/transport/http"
	"github.com/nojyerac/semaphore/data"
	mockdata "github.com/nojyerac/semaphore/mocks/data"
	"github.com/nojyerac/semaphore/security"
	transporthttp "github.com/nojyerac/semaphore/transport/http"
	"github.com/nojyerac/semaphore/transport/rpc"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/mock"
)

const (
	headIssuer   = "semaphore-test"
	headAudience = "semaphore-api"
	headSecret   = "test-secret"
)

func readerAuthHeader() string {
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":   "test-user",
		"iss":   headIssuer,
		"aud":   headAudience,
		"roles": []string{security.RoleReader},
		"exp":   time.Now().Add(time.Hour).Unix(),
	})
	signed, err := token.SignedString([]byte(headSecret))
	Expect(err).NotTo(HaveOccurred())
	return "Bearer " + signed
}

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
	// ServeMux also serves HEAD on GET routes.
	if method == http.MethodGet {
		r.routes = append(r.routes, authz.HTTPOperation(http.MethodHead, "/api"+path))
	}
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

	DescribeTable("HEAD on a read route",
		func(path string, expectData func(*mockdata.MockDataEngine)) {
			source := &mockdata.MockDataEngine{}
			validator := auth.NewValidator(&auth.Configuration{
				Issuer:     headIssuer,
				Audience:   headAudience,
				HMACSecret: headSecret,
			})
			server := libhttp.NewServer(
				&libhttp.Configuration{},
				libhttp.WithLogger(log.NewLogger(log.NewConfiguration(), log.WithOutput(GinkgoWriter))),
				libhttp.WithAuthMiddleware(validator, security.HTTPPolicyMap()),
			)
			transporthttp.RegisterRoutes(source, server)

			anonymous := httptest.NewRecorder()
			server.ServeHTTP(anonymous, httptest.NewRequest(http.MethodHead, path, http.NoBody))
			Expect(anonymous.Code).To(Equal(http.StatusUnauthorized))

			expectData(source)
			request := httptest.NewRequest(http.MethodHead, path, http.NoBody)
			request.Header.Set("Authorization", readerAuthHeader())
			reader := httptest.NewRecorder()
			server.ServeHTTP(reader, request)
			Expect(reader.Code).To(Equal(http.StatusOK))

			source.AssertExpectations(GinkgoT())
		},
		Entry("the flag list", "/api/flags", func(source *mockdata.MockDataEngine) {
			source.On("GetFlags", mock.Anything).Return([]*data.FeatureFlag{}, nil).Once()
		}),
		Entry("a single flag", "/api/flags/flag1", func(source *mockdata.MockDataEngine) {
			source.On("GetFlagByID", mock.Anything, "flag1").Return(&data.FeatureFlag{ID: "flag1"}, nil).Once()
		}),
	)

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

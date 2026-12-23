package http_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"

	"github.com/nojyerac/go-lib/auth"
	"github.com/nojyerac/go-lib/health"
	"github.com/nojyerac/go-lib/log"
	libhttp "github.com/nojyerac/go-lib/transport/http"
	"github.com/nojyerac/semaphore/data"
	mockdata "github.com/nojyerac/semaphore/mocks/data"
	"github.com/nojyerac/semaphore/security"
	. "github.com/nojyerac/semaphore/transport/http"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/mock"
)

const (
	evaluateSuffix = "/evaluate"
	// UpdateFlag validates the path id as a UUIDv4.
	routedFlagID  = "3d2f1c0a-9b8e-4f6d-8a5c-1e2d3c4b5a69"
	validFlagBody = `{"name":"routed-flag","enabled":true,` +
		`"strategies":[{"type":"percentage_rollout","payload":{"percentage":50}}]}`
	validEvaluateBody = `{"userID":"0b7e4a52-3f7a-4a57-9a55-2f7d0f3c1a11",` +
		`"groupIDs":["7c9e6679-7425-40de-944b-e07fc1f90ae7"]}`
)

// recordingServer records the routes RegisterRoutes adds and passes them on to
// the real server.
type recordingServer struct {
	libhttp.Server
	patterns []string
}

func (s *recordingServer) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	s.patterns = append(s.patterns, pattern)
	s.Server.HandleFunc(pattern, handler)
}

func (s *recordingServer) Handle(pattern string, handler http.Handler) {
	s.patterns = append(s.patterns, pattern)
	s.Server.Handle(pattern, handler)
}

type passingChecker struct{ health.Checker }

func (passingChecker) Passed() bool   { return true }
func (passingChecker) String() string { return "ok" }

var _ = Describe("Router authentication", func() {
	var (
		mockData *mockdata.MockDataEngine
		srv      *recordingServer
	)

	BeforeEach(func() {
		// The mock has no expectations unless a spec adds one, so a request that
		// reaches the data engine fails the spec.
		mockData = &mockdata.MockDataEngine{}
		validator := auth.NewValidator(&auth.Configuration{
			Issuer:     testIssuer,
			Audience:   testAud,
			HMACSecret: testSecret,
		})
		l := log.NewLogger(log.NewConfiguration(), log.WithOutput(GinkgoWriter))
		srv = &recordingServer{Server: libhttp.NewServer(
			&libhttp.Configuration{},
			libhttp.WithLogger(l),
			libhttp.WithHealthChecker(passingChecker{}),
			libhttp.WithMetricsHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			})),
			libhttp.WithAuthMiddleware(validator, security.HTTPPolicyMap()),
		)}
		RegisterRoutes(mockData, srv)
	})

	send := func(method, target, authorization string) int {
		body := validFlagBody
		if strings.HasSuffix(target, evaluateSuffix) {
			body = validEvaluateBody
		}
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w.Code
	}

	It("refuses every registered route and method without a token", func() {
		methods := []string{
			http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
			http.MethodPatch, http.MethodDelete, http.MethodOptions, http.MethodTrace,
		}
		served := map[string][]string{}
		for _, pattern := range srv.patterns {
			method, path, ok := strings.Cut(pattern, " ")
			Expect(ok).To(BeTrue(), "route %q has no method", pattern)
			target := "/api" + strings.ReplaceAll(path, "{id}", routedFlagID)
			served[target] = append(served[target], method)
			// ServeMux also serves HEAD on GET routes.
			if method == http.MethodGet {
				served[target] = append(served[target], http.MethodHead)
			}
		}
		Expect(served).NotTo(BeEmpty())

		for target, routed := range served {
			for _, method := range methods {
				want := http.StatusMethodNotAllowed
				if slices.Contains(routed, method) {
					want = http.StatusUnauthorized
				}
				Expect(send(method, target, "")).To(Equal(want), "%s %s", method, target)
			}
		}
		Expect(mockData.Calls).To(BeEmpty())
	})

	// The refusal specs rely on these bodies and this id getting past the handlers'
	// checks, so that a request let through shows up as a data engine call.
	It("passes the request bodies on to the data engine for an admin", func() {
		mockData.On("CreateFlag", mock.Anything, mock.Anything).Return(routedFlagID, nil).Once()
		mockData.On("UpdateFlag", mock.Anything, mock.Anything).Return(nil).Once()
		mockData.On("EvaluateFlag", mock.Anything, routedFlagID, mock.Anything, mock.Anything).Return(true, nil).Once()
		admin := authHeaderForRoles(security.RoleAdmin)
		item := "/api/flags/" + routedFlagID
		Expect(send(http.MethodPost, "/api/flags", admin)).To(Equal(http.StatusCreated))
		Expect(send(http.MethodPut, item, admin)).To(Equal(http.StatusOK))
		Expect(send(http.MethodPost, item+evaluateSuffix, admin)).To(Equal(http.StatusOK))
		mockData.AssertExpectations(GinkgoT())
	})

	DescribeTable("requires a token for HEAD on a read route",
		func(target string) {
			Expect(send(http.MethodHead, target, "")).To(Equal(http.StatusUnauthorized))
			Expect(mockData.Calls).To(BeEmpty())
		},
		Entry("the flag list", "/api/flags"),
		Entry("a single flag", "/api/flags/"+routedFlagID),
	)

	It("serves HEAD on the flag list to a reader", func() {
		mockData.On("GetFlags", mock.Anything).Return([]*data.FeatureFlag{}, nil).Once()
		Expect(send(http.MethodHead, "/api/flags", authHeaderForRoles(security.RoleReader))).To(Equal(http.StatusOK))
		mockData.AssertExpectations(GinkgoT())
	})

	It("serves HEAD on a single flag to a reader", func() {
		mockData.On("GetFlagByID", mock.Anything, routedFlagID).Return(&data.FeatureFlag{ID: routedFlagID}, nil).Once()
		code := send(http.MethodHead, "/api/flags/"+routedFlagID, authHeaderForRoles(security.RoleReader))
		Expect(code).To(Equal(http.StatusOK))
		mockData.AssertExpectations(GinkgoT())
	})

	DescribeTable("requires a token whatever the {id} segment holds",
		func(id string) {
			item := "/api/flags/" + id
			for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete} {
				Expect(send(method, item, "")).To(Equal(http.StatusUnauthorized), "%s %s", method, item)
			}
			Expect(send(http.MethodPost, item+evaluateSuffix, "")).To(Equal(http.StatusUnauthorized))
			Expect(mockData.Calls).To(BeEmpty())
		},
		Entry("encoded slash", "a%2Fb"),
		Entry("leading encoded slash", "%2Fa"),
		Entry("encoded space", "%20"),
		Entry("encoded tab", "%09"),
		Entry("encoded newline", "%0A"),
		Entry("encoded no-break space", "%C2%A0"),
		Entry("leading encoded question mark", "%3Fa"),
		Entry("leading encoded hash", "%23a"),
		Entry("encoded question mark inside", "a%3Fb"),
		Entry("encoded hash inside", "a%23b"),
	)

	DescribeTable("keeps the utility endpoints reachable without a token",
		func(target string) {
			Expect(send(http.MethodGet, target, "")).To(Equal(http.StatusOK))
		},
		Entry("liveness", "/livez"),
		Entry("version", "/version"),
		Entry("health", "/healthz"),
		Entry("metrics", "/metrics"),
	)
})

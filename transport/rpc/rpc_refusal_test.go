package rpc_test

import (
	"context"
	"net"
	"time"

	"github.com/nojyerac/go-lib/auth"
	authgrpc "github.com/nojyerac/go-lib/transport/grpc"
	mockdata "github.com/nojyerac/semaphore/mocks/data"
	"github.com/nojyerac/semaphore/security"
	. "github.com/nojyerac/semaphore/transport/rpc"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"
)

var _ = Describe("RPC authentication", func() {
	It("refuses every registered method without a token", func() {
		validator := auth.NewValidator(&auth.Configuration{
			Issuer:     grpcTestIssuer,
			Audience:   grpcTestAud,
			HMACSecret: grpcTestSecret,
		})
		engine := &mockdata.MockDataEngine{}
		server := authgrpc.NewServer(
			RegisterServices(engine),
			authgrpc.AuthServerOptions(validator, security.GRPCPolicyMap())...,
		)
		listener := bufconn.Listen(1024 * 1024)
		go func() {
			defer GinkgoRecover()
			Expect(server.Serve(listener)).To(Succeed())
		}()
		DeferCleanup(server.Stop)

		conn, err := grpc.NewClient(
			"passthrough:///bufnet",
			grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(conn.Close)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		DeferCleanup(cancel)

		calls := 0
		for service, info := range server.GetServiceInfo() {
			for _, method := range info.Methods {
				name := "/" + service + "/" + method.Name
				err := conn.Invoke(ctx, name, &emptypb.Empty{}, &emptypb.Empty{})
				Expect(status.Code(err)).To(Equal(codes.Unauthenticated), name)
				calls++
			}
		}
		Expect(calls).To(BeNumerically(">", 0))
		Expect(engine.Calls).To(BeEmpty())
	})
})

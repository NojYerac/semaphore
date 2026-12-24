package main

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("notifyShutdown", func() {
	DescribeTable("relays the signal instead of letting it kill the process",
		func(ctx SpecContext, sig syscall.Signal) {
			//nolint:gosec // re-runs this test binary with fixed arguments
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSemaphore$")
			cmd.Env = append(os.Environ(), signalHelperEnv+"=1")
			stdout, err := cmd.StdoutPipe()
			Expect(err).NotTo(HaveOccurred())
			Expect(cmd.Start()).To(Succeed())

			out := bufio.NewReader(stdout)
			Expect(out.ReadString('\n')).To(Equal("ready\n"))
			Expect(cmd.Process.Signal(sig)).To(Succeed())

			rest, err := io.ReadAll(out)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(rest)).To(ContainSubstring("received " + sig.String()))
			Expect(cmd.Wait()).To(Succeed())
		},
		Entry("SIGINT", syscall.SIGINT, SpecTimeout(30*time.Second)),
		Entry("SIGTERM", syscall.SIGTERM, SpecTimeout(30*time.Second)),
	)
})

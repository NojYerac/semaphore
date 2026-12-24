package main

import (
	"fmt"
	"os"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// signalHelperEnv makes the test binary act as a process that waits for a
// shutdown signal. Signals are sent to that child process because Ginkgo
// handles SIGINT and SIGTERM itself in the test process.
const signalHelperEnv = "SEMAPHORE_TEST_SIGNAL_HELPER"

func TestSemaphore(t *testing.T) {
	if os.Getenv(signalHelperEnv) != "" {
		sigChan := make(chan os.Signal, 1)
		notifyShutdown(sigChan)
		fmt.Println("ready")
		fmt.Println("received", <-sigChan)
		return
	}
	RegisterFailHandler(Fail)
	RunSpecs(t, "Semaphore Suite")
}

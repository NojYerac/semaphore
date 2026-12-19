package db

import (
	"bytes"
	"context"
	"database/sql"
	"errors"

	"github.com/nojyerac/go-lib/db"
	"github.com/nojyerac/go-lib/log"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// rollbackTx returns a configured error from Rollback.
type rollbackTx struct {
	db.Tx
	err error
}

func (t *rollbackTx) Rollback(_ context.Context) error {
	return t.err
}

var _ = Describe("rollbackOnError", func() {
	var (
		buf *bytes.Buffer
		ctx context.Context
	)
	BeforeEach(func() {
		buf = &bytes.Buffer{}
		l := log.NewLogger(log.NewConfiguration(), log.WithOutput(buf))
		ctx = log.WithLogger(context.Background(), l)
	})

	It("logs an unexpected rollback failure", func() {
		rollbackOnError(ctx, &rollbackTx{err: errors.New("connection reset")})
		Expect(buf.String()).To(ContainSubstring("rollback failed: connection reset"))
	})

	It("does not log when the transaction is already closed", func() {
		rollbackOnError(ctx, &rollbackTx{err: sql.ErrTxDone})
		Expect(buf.String()).NotTo(ContainSubstring("rollback failed"))
	})

	It("does not log when rollback succeeds", func() {
		rollbackOnError(ctx, &rollbackTx{})
		Expect(buf.String()).NotTo(ContainSubstring("rollback failed"))
	})
})

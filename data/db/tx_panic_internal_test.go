package db

import (
	"context"
	"database/sql"

	"github.com/nojyerac/go-lib/db"
	"github.com/nojyerac/semaphore/data"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// panickingTx panics on every statement and records whether it was rolled back.
type panickingTx struct {
	db.Tx
	rolledBack bool
}

func (t *panickingTx) Exec(_ context.Context, _ string, _ ...interface{}) (sql.Result, error) {
	panic("boom")
}

func (t *panickingTx) Get(_ context.Context, _ interface{}, _ string, _ ...interface{}) error {
	panic("boom")
}

func (t *panickingTx) Rollback(_ context.Context) error {
	t.rolledBack = true
	return nil
}

type panickingDatabase struct {
	db.Database
	tx *panickingTx
}

func (d *panickingDatabase) Begin(_ context.Context) (db.Tx, error) {
	return d.tx, nil
}

var _ = Describe("DataSource panics inside a transaction", func() {
	var (
		tx *panickingTx
		ds *DataSource
	)
	BeforeEach(func() {
		tx = &panickingTx{}
		ds = &DataSource{db: &panickingDatabase{tx: tx}}
	})

	It("CreateFlag returns an error and an empty ID instead of succeeding", func() {
		id, err := ds.CreateFlag(context.Background(), &data.FeatureFlag{Name: "new-flag"})
		Expect(err).To(MatchError(ContainSubstring("create flag panicked: boom")))
		Expect(id).To(BeEmpty())
		Expect(tx.rolledBack).To(BeTrue())
	})

	It("UpdateFlag returns an error instead of succeeding", func() {
		err := ds.UpdateFlag(context.Background(), &data.FeatureFlag{ID: "id", Name: "flag"})
		Expect(err).To(MatchError(ContainSubstring("update flag panicked: boom")))
		Expect(tx.rolledBack).To(BeTrue())
	})

	It("DeleteFlag returns an error instead of succeeding", func() {
		err := ds.DeleteFlag(context.Background(), "id")
		Expect(err).To(MatchError(ContainSubstring("delete flag panicked: boom")))
		Expect(tx.rolledBack).To(BeTrue())
	})
})

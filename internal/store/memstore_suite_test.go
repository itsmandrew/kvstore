package store_test

import (
	"testing"

	"github.com/itsmandrew/kvstore/internal/store"
	"github.com/itsmandrew/kvstore/internal/store/storetest"
)

func TestMemStore(t *testing.T) {
	storetest.RunStoreSuite(t, func(t *testing.T) store.Store {
		return store.NewMemStore()
	})
}

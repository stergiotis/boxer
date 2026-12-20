package example

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/storage/recordstore"
	"github.com/stergiotis/boxer/public/storage/recordstore/chexec"
)

// A row carrying Identity's optional Nick but not its required Status is a
// partial Identity. ScanIdentity reads it and fails with an error naming the
// absent slot, where the Filter alone would drop it without trace.
func TestDeviceStoreScanSurfacesPartialRow(t *testing.T) {
	t.Parallel()
	local, err := chexec.NewLocalExecutor(t.TempDir(), nil)
	if err != nil {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	ctx := context.Background()
	st := NewDeviceStore(local, nil, DeviceStoreConfig{})
	require.NoError(t, st.EnsureTable(ctx))

	t0 := time.Unix(1_600_000_000, 0).UTC()
	require.NoError(t, st.IngestIdentity(ctx, t0, []Identity{{ID: 1, Status: "IDLE"}}))
	require.NoError(t, st.IngestIdentity(ctx, t0, []Identity{{ID: 2, Status: "IDLE", Nick: option.Some("nick")}}))
	_, err = st.Flush(ctx)
	require.NoError(t, err)

	// Copy entity 2's row as entity 3, keeping only the Nick attribute of the
	// symbol section (the second one). The subquery keeps the key's REPLACE
	// alias out of the WHERE.
	const (
		val    = `"tv:symbol:value:val:s:124::I:0::data"`
		lr     = `"tv:symbol:lr:lr:u64:1247:::0::data"`
		lrcard = `"tv:symbol:lrcard:lrcard:u64:4E:::0::data"`
	)
	require.NoError(t, local.Exec(ctx, "INSERT INTO "+DeviceTableName+
		" SELECT * REPLACE (toUInt64(3) AS "+DeviceColKey+", arraySlice("+val+", 2, 1) AS "+val+
		", arraySlice("+lr+", 2, 1) AS "+lr+", arraySlice("+lrcard+", 2, 1) AS "+lrcard+")"+
		" FROM (SELECT * FROM "+DeviceTableName+" WHERE "+DeviceColKey+" = 2)"))

	// The decode works per record, so the error ends the scan before any
	// entity of the batch is yielded.
	var scanErr error
	for _, rerr := range st.ScanIdentity(ctx, recordstore.ScanOpts{}) {
		if rerr != nil {
			scanErr = rerr
			break
		}
	}
	require.ErrorContains(t, scanErr, "symbol@deviceStatus")

	// Without entity 3, both Identity rows scan as before.
	n := 0
	for ent, rerr := range st.ScanIdentity(ctx, recordstore.ScanOpts{ExtraPredicate: DeviceColKey + " != 3"}) {
		require.NoError(t, rerr)
		require.True(t, ent.Identity.Has)
		n++
	}
	require.Equal(t, 2, n)
}

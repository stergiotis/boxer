package hostboot

import (
	"context"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/keelson/data/storeexec"
	"github.com/stergiotis/boxer/public/keelson/runtime/cell"
	"github.com/stergiotis/boxer/public/keelson/runtime/headstore"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/storage/recordstore/evidence/anchor"
	"github.com/stergiotis/boxer/public/storage/recordstore/evidence/anchor/anchorsql"
)

// anchorStoreTimeout bounds provisioning the organisation's table at boot.
const anchorStoreTimeout = 10 * time.Second

// brokenAnchorStore fails closed when a managed host was configured with an
// organisation anchor store that could not be reached or provisioned at boot.
type brokenAnchorStore struct {
	err error
}

func (inst brokenAnchorStore) Append(_ context.Context, _ anchor.Head) (r anchor.Receipt, err error) {
	return r, inst.err
}

func (inst brokenAnchorStore) Read(_ context.Context, _ string, _ uint64) (heads []anchor.Anchored, err error) {
	return nil, inst.err
}

// orgAnchorStore is the organisation's anchor store where
// BOXER_ANCHOR_STORE_URL names one and its table provisions. On an unmanaged
// host a connection or provisioning failure falls back to the memory store;
// on a managed host it returns a failing store so anchor appends and L32
// checks fail closed rather than silently reporting local memory anchors.
func orgAnchorStore(ctx context.Context, runId string, logger zerolog.Logger) (st anchor.StoreI) {
	url := headstore.OrgStoreURL.Get()
	if url == "" {
		return anchor.NewMemStore()
	}
	managed := cell.ManagedEnv.Get()
	exec, err := storeexec.New(chclient.New(chclient.Config{URL: url, User: headstore.OrgStoreUser.Get(), Password: headstore.OrgStorePassword.Get()}, nil), nil)
	if err != nil {
		if managed {
			logger.Error().Err(err).Str("url", env.RedactURL(url)).Msg("anchor: the organisation's store cannot be reached on a managed host; failing closed")
			return brokenAnchorStore{err: eh.Errorf("anchor store unavailable: %w", err)}
		}
		logger.Warn().Err(err).Str("url", env.RedactURL(url)).Msg("anchor: the organisation's store cannot be reached; heads are anchored in memory, not durably")
		return anchor.NewMemStore()
	}
	org := anchorsql.New(exec, headstore.OrgStoreTable.Get(), runId)
	pctx, cancel := context.WithTimeout(ctx, anchorStoreTimeout)
	defer cancel()
	if err = org.Provision(pctx); err != nil {
		if managed {
			logger.Error().Err(err).Str("url", env.RedactURL(url)).Msg("anchor: the organisation's store refused its table on a managed host; failing closed")
			return brokenAnchorStore{err: eh.Errorf("anchor store provisioning failed: %w", err)}
		}
		logger.Warn().Err(err).Str("url", env.RedactURL(url)).Msg("anchor: the organisation's store refused its table; heads are anchored in memory, not durably")
		return anchor.NewMemStore()
	}
	logger.Info().Str("url", env.RedactURL(url)).Str("table", headstore.OrgStoreTable.Get()).Msg("anchor: heads are anchored in the organisation's store")
	return org
}

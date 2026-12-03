// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"crypto/ed25519"
	"fmt"
	"slices"
	"time"

	"github.com/armon/go-metrics"
	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-memdb"

	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/state"
	"github.com/open-wander/wander/nomad/structs"
)

// Keyring endpoint serves RPCs for root key management
type Keyring struct {
	srv    *Server
	ctx    *RPCContext
	logger hclog.Logger

	encrypter *Encrypter
}

func NewKeyringEndpoint(srv *Server, ctx *RPCContext, enc *Encrypter) *Keyring {
	return &Keyring{srv: srv, ctx: ctx, logger: srv.logger.Named("keyring"), encrypter: enc}
}

func (k *Keyring) Rotate(args *structs.KeyringRotateRootKeyRequest, reply *structs.KeyringRotateRootKeyResponse) error {

	authErr := k.srv.Authenticate(k.ctx, args)
	if done, err := k.srv.forward("Keyring.Rotate", args, args, reply); done {
		return err
	}
	k.srv.MeasureRPCRate("keyring", structs.RateMetricWrite, args)
	if authErr != nil {
		return structs.ErrPermissionDenied
	}
	defer metrics.MeasureSince([]string{"nomad", "keyring", "rotate"}, time.Now())

	if aclObj, err := k.srv.ResolveACL(args); err != nil {
		return err
	} else if aclObj != nil && !aclObj.IsManagement() {
		return structs.ErrPermissionDenied
	}

	if args.Algorithm == "" {
		args.Algorithm = structs.EncryptionAlgorithmAES256GCM
	}

	published, err := k.srv.fsm.State().GetPrepublishedRootKeyMeta(nil)
	if err != nil {
		return err
	}
	promotable := published != nil
	if promotable {
		_, keyErr := k.encrypter.GetKey(published.KeyID)
		promotable = keyErr == nil
	}

	var meta *structs.RootKeyMeta
	var index uint64
	switch {
	case args.Prepublish && published != nil:
		reply.Key = published
		reply.Index = published.ModifyIndex
		return nil // one prepublished key at a time
	case args.Prepublish:
		meta, index, err = k.srv.createRootKey(args.Algorithm,
			structs.RootKeyStatePrepublished, false, args.WriteRequest)
	case args.Promote && promotable:
		meta, index, err = k.srv.promoteRootKey(published, args.Full, args.WriteRequest)
	default:
		// A new key replaces a prepublished one that shares a possibly leaked
		// keystore or never reached this server, so that key is retired first
		if published != nil {
			err = k.srv.retireRootKey(published, args.WriteRequest)
		}
		if err == nil {
			meta, index, err = k.srv.createRootKey(args.Algorithm,
				structs.RootKeyStateActive, args.Full, args.WriteRequest)
		}
	}
	if err != nil {
		return err
	}
	reply.Key = meta
	reply.Index = index

	if args.Full && !args.Prepublish {
		// like most core jobs, we don't commit this to raft b/c it's not
		// going to be periodically recreated and the ACL is from this leader
		eval := &structs.Evaluation{
			ID:          uuid.Generate(),
			Namespace:   "-",
			Priority:    structs.CoreJobPriority,
			Type:        structs.JobTypeCore,
			TriggeredBy: structs.EvalTriggerJobRegister,
			JobID:       structs.CoreJobVariablesRekey,
			Status:      structs.EvalStatusPending,
			ModifyIndex: index,
			LeaderACL:   k.srv.getLeaderAcl(),
		}
		k.srv.evalBroker.Enqueue(eval)
	}

	return nil
}

// createRootKey makes a new root key in the given state, adds it to the local
// keystore and records its metadata through Raft, returning the metadata and
// its Raft index. The keystore comes first so that followers never ask for a
// key the leader cannot serve yet.
func (s *Server) createRootKey(algorithm structs.EncryptionAlgorithm, state structs.RootKeyState,
	rekey bool, wr structs.WriteRequest) (*structs.RootKeyMeta, uint64, error) {

	rootKey, err := structs.NewRootKey(algorithm)
	if err != nil {
		return nil, 0, err
	}
	rootKey.Meta.State = state
	if rootKey.Meta.Active() {
		rootKey.Meta.ActivateTime = rootKey.Meta.CreateTime
	}

	if err := s.encrypter.AddKey(rootKey); err != nil {
		return nil, 0, err
	}

	req := structs.KeyringUpdateRootKeyMetaRequest{
		RootKeyMeta:  rootKey.Meta,
		Rekey:        rekey,
		WriteRequest: wr,
	}
	_, index, err := s.raftApply(structs.RootKeyMetaUpsertRequestType, req)
	if err != nil {
		return nil, 0, err
	}
	return rootKey.Meta, index, nil
}

// promoteRootKey makes a prepublished key active through Raft. The upsert
// counts it as a rotation, so the previous active key goes inactive, or
// rekeying when rekey is set, in the same transaction.
func (s *Server) promoteRootKey(published *structs.RootKeyMeta, rekey bool,
	wr structs.WriteRequest) (*structs.RootKeyMeta, uint64, error) {

	// A key that has not reached this server yet could not sign or encrypt
	if _, err := s.encrypter.GetKey(published.KeyID); err != nil {
		return nil, 0, fmt.Errorf("prepublished key %s is not in the local keyring: %w",
			published.KeyID, err)
	}

	meta := published.Copy()
	meta.SetActive()
	meta.ActivateTime = time.Now().UTC().UnixNano()
	req := structs.KeyringUpdateRootKeyMetaRequest{
		RootKeyMeta:  meta,
		Rekey:        rekey,
		WriteRequest: wr,
	}
	_, index, err := s.raftApply(structs.RootKeyMetaUpsertRequestType, req)
	if err != nil {
		return nil, 0, err
	}
	return meta, index, nil
}

// retireRootKey makes a prepublished key inactive through Raft, so it is never
// promoted and key GC can remove it.
func (s *Server) retireRootKey(published *structs.RootKeyMeta, wr structs.WriteRequest) error {
	meta := published.Copy()
	meta.SetInactive()
	req := structs.KeyringUpdateRootKeyMetaRequest{
		RootKeyMeta:  meta,
		WriteRequest: wr,
	}
	_, _, err := s.raftApply(structs.RootKeyMetaUpsertRequestType, req)
	return err
}

// backfillRootKeyPublicKeys stores the public key of every root key whose
// metadata has none, deriving it from the key material, so keys made by 0.1.x
// reach the JWKS. A key this server holds no material for is logged and skipped.
func (s *Server) backfillRootKeyPublicKeys() error {
	iter, err := s.fsm.State().RootKeyMetas(nil)
	if err != nil {
		return err
	}
	var missing []*structs.RootKeyMeta
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		if meta := raw.(*structs.RootKeyMeta); len(meta.PublicKey) == 0 {
			missing = append(missing, meta)
		}
	}

	for _, meta := range missing {
		key, err := s.encrypter.GetKey(meta.KeyID)
		if err != nil {
			s.logger.Named("keyring").Warn("cannot publish root key without its material", "key_id", meta.KeyID, "error", err)
			continue
		}
		update := meta.Copy()
		update.PublicKey = ed25519.NewKeyFromSeed(key).Public().(ed25519.PublicKey)
		req := structs.KeyringUpdateRootKeyMetaRequest{RootKeyMeta: update}
		if _, _, err := s.raftApply(structs.RootKeyMetaUpsertRequestType, req); err != nil {
			return err
		}
	}
	return nil
}

func (k *Keyring) List(args *structs.KeyringListRootKeyMetaRequest, reply *structs.KeyringListRootKeyMetaResponse) error {

	authErr := k.srv.Authenticate(k.ctx, args)
	if done, err := k.srv.forward("Keyring.List", args, args, reply); done {
		return err
	}
	k.srv.MeasureRPCRate("keyring", structs.RateMetricList, args)
	if authErr != nil {
		return structs.ErrPermissionDenied
	}

	defer metrics.MeasureSince([]string{"nomad", "keyring", "list"}, time.Now())

	// we need to allow both humans with management tokens and
	// non-leader servers to list keys, in order to support
	// replication
	err := validateTLSCertificateLevel(k.srv, k.ctx, tlsCertificateLevelServer)
	if err != nil {
		if aclObj, err := k.srv.ResolveACL(args); err != nil {
			return err
		} else if aclObj != nil && !aclObj.IsManagement() {
			return structs.ErrPermissionDenied
		}
	}

	// Setup the blocking query
	opts := blockingOptions{
		queryOpts: &args.QueryOptions,
		queryMeta: &reply.QueryMeta,
		run: func(ws memdb.WatchSet, s *state.StateStore) error {

			// retrieve all the key metadata
			snap, err := k.srv.fsm.State().Snapshot()
			if err != nil {
				return err
			}
			iter, err := snap.RootKeyMetas(ws)
			if err != nil {
				return err
			}

			keys := []*structs.RootKeyMeta{}
			for {
				raw := iter.Next()
				if raw == nil {
					break
				}
				keyMeta := raw.(*structs.RootKeyMeta)
				keys = append(keys, keyMeta)
			}
			reply.Keys = keys
			return k.srv.replySetIndex(state.TableRootKeyMeta, &reply.QueryMeta)
		},
	}
	return k.srv.blockingRPC(&opts)
}

// ListPublic returns the public signing key of every root key in Raft. It
// needs no authorization, so identity verifiers can fetch keys through any agent.
func (k *Keyring) ListPublic(args *structs.KeyringListPublicRequest, reply *structs.KeyringListPublicResponse) error {

	// Authentication only feeds the rate metrics; public keys need no ACL
	_ = k.srv.Authenticate(k.ctx, args)
	if done, err := k.srv.forward("Keyring.ListPublic", args, args, reply); done {
		return err
	}
	k.srv.MeasureRPCRate("keyring", structs.RateMetricList, args)
	defer metrics.MeasureSince([]string{"nomad", "keyring", "list_public"}, time.Now())

	opts := blockingOptions{
		queryOpts: &args.QueryOptions,
		queryMeta: &reply.QueryMeta,
		run: func(ws memdb.WatchSet, store *state.StateStore) error {
			iter, err := store.RootKeyMetas(ws)
			if err != nil {
				return err
			}

			keys := []*structs.KeyringPublicKey{}
			for raw := iter.Next(); raw != nil; raw = iter.Next() {
				meta := raw.(*structs.RootKeyMeta)
				if len(meta.PublicKey) == 0 {
					continue
				}
				keys = append(keys, &structs.KeyringPublicKey{
					KeyID:      meta.KeyID,
					Algorithm:  structs.PublicKeyAlgorithmEdDSA,
					PublicKey:  slices.Clone(meta.PublicKey),
					CreateTime: meta.CreateTime,
				})
			}
			reply.PublicKeys = keys
			reply.Issuer = k.srv.config.OIDCIssuer
			return k.srv.replySetIndexFloor(state.TableRootKeyMeta, &reply.QueryMeta)
		},
	}
	return k.srv.blockingRPC(&opts)
}

// Update updates an existing key in the keyring, including both the
// key material and metadata.
func (k *Keyring) Update(args *structs.KeyringUpdateRootKeyRequest, reply *structs.KeyringUpdateRootKeyResponse) error {

	authErr := k.srv.Authenticate(k.ctx, args)
	if done, err := k.srv.forward("Keyring.Update", args, args, reply); done {
		return err
	}
	k.srv.MeasureRPCRate("keyring", structs.RateMetricWrite, args)
	if authErr != nil {
		return structs.ErrPermissionDenied
	}

	defer metrics.MeasureSince([]string{"nomad", "keyring", "update"}, time.Now())

	if aclObj, err := k.srv.ResolveACL(args); err != nil {
		return err
	} else if aclObj != nil && !aclObj.IsManagement() {
		return structs.ErrPermissionDenied
	}

	err := k.validateUpdate(args)
	if err != nil {
		return err
	}

	// make sure it's been added to the local keystore before we write
	// it to raft, so that followers don't try to Get a key that
	// hasn't yet been written to disk
	err = k.encrypter.AddKey(args.RootKey)
	if err != nil {
		return err
	}

	// unwrap the request to turn it into a meta update only
	metaReq := &structs.KeyringUpdateRootKeyMetaRequest{
		RootKeyMeta:  args.RootKey.Meta,
		WriteRequest: args.WriteRequest,
	}

	// update the metadata via Raft
	_, index, err := k.srv.raftApply(structs.RootKeyMetaUpsertRequestType, metaReq)
	if err != nil {
		return err
	}

	reply.Index = index
	return nil
}

// validateUpdate validates both the request and that any change to an
// existing key is valid
func (k *Keyring) validateUpdate(args *structs.KeyringUpdateRootKeyRequest) error {

	err := args.RootKey.Meta.Validate()
	if err != nil {
		return err
	}
	if len(args.RootKey.Key) == 0 {
		return fmt.Errorf("root key material is required")
	}

	// lookup any existing key and validate the update
	snap, err := k.srv.fsm.State().Snapshot()
	if err != nil {
		return err
	}
	ws := memdb.NewWatchSet()
	keyMeta, err := snap.RootKeyMetaByID(ws, args.RootKey.Meta.KeyID)
	if err != nil {
		return err
	}
	if keyMeta != nil && keyMeta.Algorithm != args.RootKey.Meta.Algorithm {
		return fmt.Errorf("root key algorithm cannot be changed after a key is created")
	}

	return nil
}

// Get retrieves an existing key from the keyring, including both the
// key material and metadata. It is used only for replication.
func (k *Keyring) Get(args *structs.KeyringGetRootKeyRequest, reply *structs.KeyringGetRootKeyResponse) error {

	authErr := k.srv.Authenticate(k.ctx, args)

	// ensure that only another server can make this request
	err := validateTLSCertificateLevel(k.srv, k.ctx, tlsCertificateLevelServer)
	if err != nil {
		return err
	}
	if done, err := k.srv.forward("Keyring.Get", args, args, reply); done {
		return err
	}
	k.srv.MeasureRPCRate("keyring", structs.RateMetricRead, args)
	if authErr != nil {
		return structs.ErrPermissionDenied
	}
	defer metrics.MeasureSince([]string{"nomad", "keyring", "get"}, time.Now())

	if args.KeyID == "" {
		return fmt.Errorf("root key ID is required")
	}

	// Setup the blocking query
	opts := blockingOptions{
		queryOpts: &args.QueryOptions,
		queryMeta: &reply.QueryMeta,
		run: func(ws memdb.WatchSet, s *state.StateStore) error {

			// retrieve the key metadata
			snap, err := k.srv.fsm.State().Snapshot()
			if err != nil {
				return err
			}
			keyMeta, err := snap.RootKeyMetaByID(ws, args.KeyID)
			if err != nil {
				return err
			}
			if keyMeta == nil {
				return k.srv.replySetIndex(state.TableRootKeyMeta, &reply.QueryMeta)
			}

			// retrieve the key material from the keyring
			key, err := k.encrypter.GetKey(keyMeta.KeyID)
			if err != nil {
				return err
			}
			rootKey := &structs.RootKey{
				Meta: keyMeta,
				Key:  key,
			}
			reply.Key = rootKey
			return k.srv.replySetIndexFloor(state.TableRootKeyMeta, &reply.QueryMeta)
		},
	}
	return k.srv.blockingRPC(&opts)
}

func (k *Keyring) Delete(args *structs.KeyringDeleteRootKeyRequest, reply *structs.KeyringDeleteRootKeyResponse) error {

	authErr := k.srv.Authenticate(k.ctx, args)
	if done, err := k.srv.forward("Keyring.Delete", args, args, reply); done {
		return err
	}
	k.srv.MeasureRPCRate("keyring", structs.RateMetricWrite, args)
	if authErr != nil {
		return structs.ErrPermissionDenied
	}

	defer metrics.MeasureSince([]string{"nomad", "keyring", "delete"}, time.Now())

	if aclObj, err := k.srv.ResolveACL(args); err != nil {
		return err
	} else if aclObj != nil && !aclObj.IsManagement() {
		return structs.ErrPermissionDenied
	}

	if args.KeyID == "" {
		return fmt.Errorf("root key ID is required")
	}

	// lookup any existing key and validate the delete
	snap, err := k.srv.fsm.State().Snapshot()
	if err != nil {
		return err
	}
	ws := memdb.NewWatchSet()
	keyMeta, err := snap.RootKeyMetaByID(ws, args.KeyID)
	if err != nil {
		return err
	}
	if keyMeta == nil {
		return nil // safe to bail out early
	}
	if keyMeta.Active() {
		return fmt.Errorf("active root key cannot be deleted - call rotate first")
	}
	if !args.Force {
		inUse, err := snap.IsRootKeyMetaInUse(args.KeyID)
		if err != nil {
			return err
		}
		if inUse {
			return fmt.Errorf("root key is in use by variables or live workload identities - rotate with full rekey, or force the delete")
		}
	}

	// update via Raft
	_, index, err := k.srv.raftApply(structs.RootKeyMetaDeleteRequestType, args)
	if err != nil {
		return err
	}

	reply.Index = index
	return nil
}

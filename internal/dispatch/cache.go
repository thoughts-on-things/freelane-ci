package dispatch

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
)

// caller authenticates a cache call and returns the job its runner is
// running. A runner whose job GitHub has not reported started yet gets
// FailedPrecondition, which agents retry. The runtime token must have been
// issued to that very job: its scopes are only refs, so a genuine token from
// another repository's job would otherwise write that ref's scope here.
func (s *Service) caller(ctx context.Context, header interface{ Get(string) string }, c *freelanev1.CacheCaller) (store.Job, error) {
	agent, err := s.agent(ctx, header)
	if err != nil {
		return store.Job{}, err
	}
	if s.archives == nil {
		return store.Job{}, connect.NewError(connect.CodeFailedPrecondition, errors.New("the control plane has no cache bucket"))
	}
	if c == nil || c.Runner == "" {
		return store.Job{}, connect.NewError(connect.CodeInvalidArgument, errors.New("name the calling runner"))
	}
	job, err := s.store.RunnerJob(ctx, agent.ID, c.Runner)
	if errors.Is(err, store.ErrNotFound) {
		return store.Job{}, connect.NewError(connect.CodeFailedPrecondition, errors.New("runner "+c.Runner+" is not running a job for this agent yet"))
	}
	if err != nil {
		return store.Job{}, s.internal("finding the runner's job", err)
	}
	if job.GitHubJobID == "" || !strings.EqualFold(job.GitHubJobID, c.Job) {
		s.logger.Warn("refused cache call with another job's token", "runner", c.Runner, "repo", job.Repository)
		return store.Job{}, connect.NewError(connect.CodePermissionDenied, errors.New("the runtime token belongs to another job"))
	}
	return job, nil
}

func (s *Service) LookupCache(ctx context.Context, req *connect.Request[freelanev1.LookupCacheRequest]) (*connect.Response[freelanev1.LookupCacheResponse], error) {
	job, err := s.caller(ctx, req.Header(), req.Msg.Caller)
	if err != nil {
		return nil, err
	}
	if len(req.Msg.Caller.ReadScopes) == 0 {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this job may not restore caches"))
	}
	entry, err := s.store.LookupCache(ctx, job.Repository, req.Msg.Caller.ReadScopes, req.Msg.Key, req.Msg.RestoreKeys, req.Msg.Version, s.now())
	if errors.Is(err, store.ErrNotFound) {
		return connect.NewResponse(&freelanev1.LookupCacheResponse{}), nil
	}
	if err != nil {
		return nil, s.internal("looking up cache", err)
	}
	url, err := s.archives.DownloadURL(entry.ID)
	if err != nil {
		return nil, s.internal("signing download URL", err)
	}
	return connect.NewResponse(&freelanev1.LookupCacheResponse{Found: true, MatchedKey: entry.Key, DownloadUrl: url}), nil
}

func (s *Service) ReserveCache(ctx context.Context, req *connect.Request[freelanev1.ReserveCacheRequest]) (*connect.Response[freelanev1.ReserveCacheResponse], error) {
	job, err := s.caller(ctx, req.Header(), req.Msg.Caller)
	if err != nil {
		return nil, err
	}
	scope := req.Msg.Caller.WriteScope
	if scope == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this job may not save caches"))
	}
	id, err := s.store.ReserveCache(ctx, store.CacheEntry{Repository: job.Repository, JobID: job.ID, Scope: scope, Key: req.Msg.Key, Version: req.Msg.Version}, s.now())
	if errors.Is(err, store.ErrConflict) {
		return connect.NewResponse(&freelanev1.ReserveCacheResponse{}), nil
	}
	if err != nil {
		return nil, s.internal("reserving cache", err)
	}
	url, err := s.archives.UploadURL(id)
	if err != nil {
		return nil, s.internal("signing upload URL", err)
	}
	return connect.NewResponse(&freelanev1.ReserveCacheResponse{Ok: true, EntryId: id, UploadUrl: url, MaxSizeBytes: s.archives.MaxSize()}), nil
}

func (s *Service) CommitCache(ctx context.Context, req *connect.Request[freelanev1.CommitCacheRequest]) (*connect.Response[freelanev1.CommitCacheResponse], error) {
	job, err := s.caller(ctx, req.Header(), req.Msg.Caller)
	if err != nil {
		return nil, err
	}
	if req.Msg.SizeBytes < 0 || req.Msg.SizeBytes > s.archives.MaxSize() {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("size is outside what the upload URL takes"))
	}
	err = s.store.CommitCache(ctx, req.Msg.EntryId, store.CacheEntry{
		Repository: job.Repository, JobID: job.ID, Scope: req.Msg.Caller.WriteScope, SizeBytes: req.Msg.SizeBytes,
	}, s.now())
	if errors.Is(err, store.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no unfinished upload with this ID for this job"))
	}
	if err != nil {
		return nil, s.internal("committing cache", err)
	}
	return connect.NewResponse(&freelanev1.CommitCacheResponse{}), nil
}

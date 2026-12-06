package im

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/redis/go-redis/v9"
)

const (
	// defaultMaxQueueSize is the maximum number of pending QA requests in the queue.
	defaultMaxQueueSize = 50
	// defaultMaxPerUser limits how many requests a single user can have queued.
	defaultMaxPerUser = 3
	// defaultWorkers is the default number of concurrent QA workers.
	defaultWorkers = 5
	// queueTimeout is how long a request can wait in the queue before being discarded.
	queueTimeout = 60 * time.Second
	// redisQueueUserTTL is the TTL for per-user queue counters in Redis.
	redisQueueUserTTL = 5 * time.Minute
	// globalGateTTL is the TTL for the global active-worker counter in Redis.
	// Acts as a safety net: if all instances crash without decrementing, the
	// counter self-heals after this duration.
	globalGateTTL = 5 * time.Minute
	// globalGateRetryInterval is how long a worker waits before retrying when the
	// global concurrency limit is reached.
	globalGateRetryInterval = 500 * time.Millisecond
)

// qaRequest represents a QA request waiting in the queue.
type qaRequest struct {
	ctx       context.Context
	cancel    context.CancelFunc
	msg       *IncomingMessage
	session   *types.Session
	agent     *types.CustomAgent
	adapter   Adapter
	channel   *IMChannel
	channelID string

	// tenant is used to resolve provider:// URLs in outbound replies (scheme-aware).
	tenant *types.Tenant

	// userKey 隔离渠道、用户和聊天；话题会话还包含 ThreadID，排队限额和 /stop 共用此作用域。
	userKey    string
	enqueuedAt time.Time
	// releaseUser owns this request's confirmed Redis reservation, or is a
	// no-op when reservation was bypassed. Assigned by Enqueue.
	releaseUser     func()
	stopTurnID      string
	releaseStopTurn func()
}

func (req *qaRequest) finish() {
	req.cancel()
	if req.releaseStopTurn != nil {
		req.releaseStopTurn()
	}
}

// QueueMetrics exposes observable queue state.
type QueueMetrics struct {
	// Depth is the current number of requests waiting in the queue.
	Depth int
	// ActiveWorkers is the number of workers currently executing a QA request.
	ActiveWorkers int64
	// TotalEnqueued is the cumulative number of requests enqueued.
	TotalEnqueued int64
	// TotalProcessed is the cumulative number of requests dequeued and executed.
	TotalProcessed int64
	// TotalRejected is the cumulative number of requests rejected (queue full / per-user limit).
	TotalRejected int64
	// TotalTimeout is the cumulative number of requests discarded due to queue timeout.
	TotalTimeout int64
}

// qaQueue is a bounded, per-user-limited request queue with a fixed worker pool.
type qaQueue struct {
	mu         sync.Mutex
	cond       *sync.Cond
	queue      []*qaRequest
	maxSize    int
	maxPerUser int
	workers    int
	perUser    map[string]int // userKey → queued count
	closed     bool

	// redis is the optional Redis client for global per-user counting.
	// When nil, only local per-user limits are enforced.
	redis *redis.Client

	// globalMaxWorkers is the maximum number of QA requests executing
	// concurrently across all instances. 0 means no global limit.
	// Enforced via Redis INCR/DECR on RedisKeyGlobalGate.
	globalMaxWorkers int

	// metrics
	activeWorkers  atomic.Int64
	totalEnqueued  atomic.Int64
	totalProcessed atomic.Int64
	totalRejected  atomic.Int64
	totalTimeout   atomic.Int64

	// handler is called by workers to execute the QA request.
	handler func(req *qaRequest)
}

// newQAQueue creates a new bounded queue with the given worker count.
// globalMaxWorkers controls cross-instance concurrency (0 = no limit).
// redisClient may be nil for single-instance mode.
func newQAQueue(workers, maxSize, maxPerUser, globalMaxWorkers int, handler func(req *qaRequest), redisClient *redis.Client) *qaQueue {
	q := &qaQueue{
		queue:            make([]*qaRequest, 0, maxSize),
		maxSize:          maxSize,
		maxPerUser:       maxPerUser,
		workers:          workers,
		globalMaxWorkers: globalMaxWorkers,
		perUser:          make(map[string]int),
		redis:            redisClient,
		handler:          handler,
	}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// Start launches the worker goroutines and the metrics reporter. Call Stop to shut down.
func (q *qaQueue) Start(stopCh <-chan struct{}) {
	for i := 0; i < q.workers; i++ {
		go q.runWorker(i)
	}
	go q.metricsLoop(stopCh)
}

// Stop signals all workers to exit after draining.
func (q *qaQueue) Stop() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.cond.Broadcast()
}

// Enqueue adds a request to the queue. Returns the queue position (0-based)
// or an error if the queue is full or per-user limit is reached.
func (q *qaQueue) Enqueue(req *qaRequest) (position int, err error) {
	// Check global per-user limit via Redis before acquiring local lock.
	releaseUser, err := q.redisCheckAndIncrUser(context.Background(), req.userKey)
	if err != nil {
		q.totalRejected.Add(1)
		return 0, err
	}
	req.releaseUser = releaseUser

	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		req.releaseUser()
		return 0, fmt.Errorf("queue is closed")
	}

	if len(q.queue) >= q.maxSize {
		depth := len(q.queue)
		q.mu.Unlock()
		req.releaseUser()
		q.totalRejected.Add(1)
		return 0, fmt.Errorf("queue full (%d/%d)", depth, q.maxSize)
	}

	// Local per-user check: only useful when Redis is nil (single-instance mode).
	// When Redis is available, redisCheckAndIncrUser already enforces the global
	// per-user limit across all instances, making this local check redundant.
	if q.redis == nil && q.perUser[req.userKey] >= q.maxPerUser {
		count := q.perUser[req.userKey]
		q.mu.Unlock()
		q.totalRejected.Add(1)
		return 0, fmt.Errorf("per-user queue limit reached (%d/%d)", count, q.maxPerUser)
	}

	req.enqueuedAt = time.Now()
	q.queue = append(q.queue, req)
	if q.redis == nil {
		q.perUser[req.userKey]++
	}
	q.totalEnqueued.Add(1)
	pos := len(q.queue) - 1

	q.cond.Signal()
	q.mu.Unlock()
	return pos, nil
}

// Remove cancels and removes a queued request, optionally targeting a specific turn.
// Returns true if a request was found and removed.
func (q *qaQueue) Remove(userKey, turnID string) bool {
	q.mu.Lock()

	for i, req := range q.queue {
		if req.userKey == userKey && (turnID == "" || req.stopTurnID == turnID) {
			copy(q.queue[i:], q.queue[i+1:])
			q.queue[len(q.queue)-1] = nil
			q.queue = q.queue[:len(q.queue)-1]
			if q.redis == nil {
				q.perUser[userKey]--
				if q.perUser[userKey] <= 0 {
					delete(q.perUser, userKey)
				}
			}
			// Redis 清理可能阻塞，只在锁内修改本地队列和计数。
			q.mu.Unlock()
			req.finish()
			req.releaseUser()
			return true
		}
	}
	q.mu.Unlock()
	return false
}

// Metrics returns a snapshot of the queue's observable state.
func (q *qaQueue) Metrics() QueueMetrics {
	q.mu.Lock()
	depth := len(q.queue)
	q.mu.Unlock()

	return QueueMetrics{
		Depth:          depth,
		ActiveWorkers:  q.activeWorkers.Load(),
		TotalEnqueued:  q.totalEnqueued.Load(),
		TotalProcessed: q.totalProcessed.Load(),
		TotalRejected:  q.totalRejected.Load(),
		TotalTimeout:   q.totalTimeout.Load(),
	}
}

func (q *qaQueue) runWorker(id int) {
	for {
		req := q.dequeue()
		if req == nil {
			return // queue closed
		}

		// Skip requests that have been cancelled or timed out while queued.
		if req.ctx.Err() != nil {
			q.totalTimeout.Add(1)
			req.releaseUser()
			req.finish()
			continue
		}

		waitDuration := time.Since(req.enqueuedAt)
		if waitDuration > queueTimeout {
			q.totalTimeout.Add(1)
			req.releaseUser()
			logger.Warnf(req.ctx, "[IM] Queue timeout: user=%s waited=%s, discarding", req.msg.UserID, waitDuration)
			_ = req.adapter.SendReply(req.ctx, req.msg, &ReplyMessage{
				Content: "您的消息等待超时，请重新发送。",
				IsFinal: true,
			})
			req.finish()
			continue
		}

		logger.Infof(req.ctx, "[IM] Dequeued: worker=%d user=%s waited=%s depth=%d",
			id, req.msg.UserID, waitDuration, q.Metrics().Depth)

		// 从本地队列取出后、拿到并发名额前，仍按排队轮次处理 /stop。
		releaseGate, proceed := q.acquireGlobalGate(req)
		if !proceed {
			// Keep cancellation during a gate wait in the timeout metric.
			q.totalTimeout.Add(1)
			req.releaseUser()
			logger.Infof(req.ctx, "[IM] QA discarded at global gate: worker=%d channel=%s waited=%s",
				id, req.channelID, time.Since(req.enqueuedAt))
			req.finish()
			continue
		}

		q.activeWorkers.Add(1)
		q.handler(req)
		q.activeWorkers.Add(-1)
		q.totalProcessed.Add(1)
		releaseGate()
		req.releaseUser()
	}
}

func (q *qaQueue) dequeue() *qaRequest {
	q.mu.Lock()
	defer q.mu.Unlock()

	for len(q.queue) == 0 && !q.closed {
		q.cond.Wait()
	}

	if q.closed && len(q.queue) == 0 {
		return nil
	}

	req := q.queue[0]
	q.queue = q.queue[1:]
	if q.redis == nil {
		q.perUser[req.userKey]--
		if q.perUser[req.userKey] <= 0 {
			delete(q.perUser, req.userKey)
		}
	}

	return req
}

// ── Redis global concurrency gate ────────────────────────────────────────────

// globalGateScript atomically increments the global active-worker counter and
// checks whether the limit is exceeded. Returns 1 if the slot was acquired, 0
// if the limit is reached, or -1 if the queued turn was stopped. On success the
// caller MUST call releaseGlobalGate.
//
// KEYS[1] = RedisKeyGlobalGate
// KEYS[2] = optional stop turn sorted set
// ARGV[1] = max allowed concurrent workers
// ARGV[2] = TTL in milliseconds (safety net)
// ARGV[3] = stopped turn member (when KEYS[2] is supplied)
var globalGateScript = redis.NewScript(`
if KEYS[2] and redis.call('ZSCORE', KEYS[2], ARGV[3]) then
    return -1
end

local key    = KEYS[1]
local maxW   = tonumber(ARGV[1])
local ttlMs  = tonumber(ARGV[2])

local count = redis.call('INCR', key)
redis.call('PEXPIRE', key, ttlMs)
if count <= maxW then
    return 1
end
redis.call('DECR', key)
return 0
`)

// acquireGlobalGate blocks until a global concurrency slot is available.
// The returned release function decrements only a confirmed Redis acquisition;
// bypassed limits and fail-open Redis errors return a no-op release. A canceled
// or remotely stopped request returns false and must not run.
func (q *qaQueue) acquireGlobalGate(req *qaRequest) (release func(), ok bool) {
	ctx := req.ctx
	if ctx.Err() != nil {
		return nil, false
	}
	if q.globalMaxWorkers <= 0 || q.redis == nil {
		return func() {}, true
	}

	keys := []string{RedisKeyGlobalGate}
	if req.stopTurnID != "" {
		keys = append(keys, RedisKeyStopTurns+req.userKey)
	}
	for {
		result, err := globalGateScript.Run(ctx, q.redis, keys,
			q.globalMaxWorkers, globalGateTTL.Milliseconds(), req.stopTurnID+"!",
		).Int64()
		if err != nil {
			if ctx.Err() != nil {
				return nil, false
			}
			// Redis error — skip global check to avoid blocking the worker.
			logger.Warnf(ctx, "[IM] Global gate Redis error (proceeding without limit): %v", err)
			return func() {}, true
		}
		switch result {
		case -1:
			logger.Debugf(ctx, "[IM] Observed /stop while waiting for global capacity: channel=%s", req.channelID)
			return nil, false
		case 1:
			return q.releaseGlobalGate, true
		}

		// Global limit reached — wait and retry.
		select {
		case <-ctx.Done():
			return nil, false
		case <-time.After(globalGateRetryInterval):
		}
	}
}

// releaseGlobalGate decrements the global active-worker counter.
func (q *qaQueue) releaseGlobalGate() {
	if q.globalMaxWorkers <= 0 || q.redis == nil {
		return
	}
	q.redis.Decr(context.Background(), RedisKeyGlobalGate)
}

// ── Redis global per-user counting ──────────────────────────────────────────

// redisCheckAndIncrUser reserves a global per-user slot. Its release callback
// decrements only a confirmed reservation. Redis failures preserve fail-open
// admission but must not release another request's slot later.
func (q *qaQueue) redisCheckAndIncrUser(ctx context.Context, userKey string) (release func(), err error) {
	if q.redis == nil {
		return func() {}, nil
	}
	key := RedisKeyQueueUser + userKey
	count, err := q.redis.Incr(ctx, key).Result()
	if err != nil {
		return func() {}, nil
	}
	q.redis.Expire(ctx, key, redisQueueUserTTL)
	if count > int64(q.maxPerUser) {
		q.redis.Decr(ctx, key)
		return nil, fmt.Errorf("global per-user queue limit reached (%d/%d)", count, q.maxPerUser)
	}
	return func() { q.redisDecrUser(context.Background(), userKey) }, nil
}

// redisDecrUser releases one slot in the global per-user counter.
func (q *qaQueue) redisDecrUser(ctx context.Context, userKey string) {
	if q.redis == nil {
		return
	}
	key := RedisKeyQueueUser + userKey
	q.redis.Decr(ctx, key)
}

// ── Metrics logging ─────────────────────────────────────────────────────────

const metricsLogInterval = 30 * time.Second

// metricsLoop periodically logs queue metrics for operational visibility.
func (q *qaQueue) metricsLoop(stopCh <-chan struct{}) {
	ticker := time.NewTicker(metricsLogInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			m := q.Metrics()
			// Only log when there is activity to avoid noise.
			if m.Depth > 0 || m.ActiveWorkers > 0 {
				logger.Infof(context.Background(),
					"[IM] Queue metrics: depth=%d active_workers=%d enqueued=%d processed=%d rejected=%d timeout=%d",
					m.Depth, m.ActiveWorkers, m.TotalEnqueued, m.TotalProcessed, m.TotalRejected, m.TotalTimeout)
			}
		case <-stopCh:
			return
		}
	}
}

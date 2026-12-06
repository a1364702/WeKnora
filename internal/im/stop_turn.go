package im

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	stopTurnTTL           = 10 * time.Minute
	stopTurnRenewInterval = stopTurnTTL / 3
	stopTurnLeasePrefix   = "im:stop:leases:"
	stopTurnQueued        = 1
	stopTurnRunning       = -1
)

// 轮次集合用 Redis 时间排序：运行中按负时间戳取最近启动的轮次，排队中按正时间戳取最早入队的轮次。
// /stop 给目标成员加 !，但保持其位置，直到清理完成；没有目标时不留下会取消后续轮次的标记。
// 租约集合单独记录每轮截止时间，续约不改变顺序，单个工作进程退出也不会留下永久占位。
const pruneStopTurns = `
local now = redis.call('TIME')
local stamp = tonumber(now[1]) * 1000000 + tonumber(now[2])
local expired = redis.call('ZRANGEBYSCORE', KEYS[2], '-inf', string.format('%.0f', stamp))
for _, turn in ipairs(expired) do
    redis.call('ZREM', KEYS[1], turn, turn .. '!')
    redis.call('ZREM', KEYS[2], turn)
end
`

const extendStopTurn = `
local deadline = stamp + tonumber(ARGV[3]) * 1000
redis.call('ZADD', KEYS[2], string.format('%.0f', deadline), ARGV[1])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
redis.call('PEXPIRE', KEYS[2], ARGV[3])
return 1
`

var registerStopTurnScript = redis.NewScript(pruneStopTurns + `
local turn = ARGV[1]
if redis.call('ZSCORE', KEYS[1], turn .. '!') then
    turn = turn .. '!'
end
redis.call('ZADD', KEYS[1], string.format('%.0f', stamp * tonumber(ARGV[2])), turn)
` + extendStopTurn)

var renewStopTurnScript = redis.NewScript(pruneStopTurns + `
if not redis.call('ZSCORE', KEYS[2], ARGV[1]) then
    return 0
end
` + extendStopTurn)

var signalStopTurnScript = redis.NewScript(pruneStopTurns + `
local turns = redis.call('ZRANGE', KEYS[1], 0, 0, 'WITHSCORES')
local turn = turns[1]
if not turn then
    return nil
end
if string.sub(turn, -1) == '!' then
    return string.sub(turn, 1, -2)
end
redis.call('ZREM', KEYS[1], turn)
redis.call('ZADD', KEYS[1], turns[2], turn .. '!')
return turn
`)

var releaseStopTurnScript = redis.NewScript(`
redis.call('ZREM', KEYS[1], ARGV[1], ARGV[1] .. '!')
return redis.call('ZREM', KEYS[2], ARGV[1])
`)

func stopTurnKeys(userKey string) []string {
	return []string{RedisKeyStopTurns + userKey, stopTurnLeasePrefix + userKey}
}

func (s *Service) registerQueuedStopTurn(req *qaRequest) {
	if s.redis == nil {
		return
	}
	req.stopTurnID = uuid.NewString()
	keys := stopTurnKeys(req.userKey)
	req.releaseStopTurn = func() {
		// 请求取消后仍须释放该轮租约，失败时由过期清理兜底。
		ctx, cancel := context.WithTimeout(context.WithoutCancel(req.ctx), time.Second)
		defer cancel()
		if err := releaseStopTurnScript.Run(ctx, s.redis, keys, req.stopTurnID).Err(); err != nil {
			logger.Warnf(ctx, "[IM] Failed to release /stop lease: channel=%s err=%v", req.channelID, err)
		}
	}
	s.registerStopTurn(req, stopTurnQueued)
	go s.renewStopTurnLease(req)
}

func (s *Service) registerStopTurn(req *qaRequest, order int) {
	if req.stopTurnID == "" {
		return
	}
	if err := registerStopTurnScript.Run(req.ctx, s.redis, stopTurnKeys(req.userKey),
		req.stopTurnID, order, stopTurnTTL.Milliseconds()).Err(); err != nil && req.ctx.Err() == nil {
		logger.Warnf(req.ctx, "[IM] Failed to register /stop turn: channel=%s order=%d err=%v",
			req.channelID, order, err)
	}
}

func (s *Service) renewStopTurnLease(req *qaRequest) {
	ticker := time.NewTicker(stopTurnRenewInterval)
	defer ticker.Stop()
	for {
		select {
		case <-req.ctx.Done():
			return
		case <-ticker.C:
			if err := s.renewStopTurn(req); err != nil && req.ctx.Err() == nil {
				logger.Warnf(req.ctx, "[IM] Failed to renew /stop lease: channel=%s err=%v", req.channelID, err)
			}
		}
	}
}

func (s *Service) renewStopTurn(req *qaRequest) error {
	return renewStopTurnScript.Run(req.ctx, s.redis, stopTurnKeys(req.userKey),
		req.stopTurnID, 0, stopTurnTTL.Milliseconds()).Err()
}

func (s *Service) stopCurrentTurn(ctx context.Context, userKey string) {
	var turnID string
	if s.redis != nil {
		var err error
		turnID, err = signalStopTurnScript.Run(ctx, s.redis, stopTurnKeys(userKey)).Text()
		if err != nil && !errors.Is(err, redis.Nil) && ctx.Err() == nil {
			logger.Warnf(ctx, "[IM] Failed to signal turn for /stop: %v", err)
		}
	}

	// 有跨实例目标时，本地只处理完全相同的轮次，不能顺带取消其他请求。
	if raw, ok := s.inflight.Load(userKey); ok {
		entry := raw.(*inflightEntry)
		if turnID == "" || entry.turnID == turnID {
			entry.cancel()
			return
		}
	}
	s.qaQueue.Remove(userKey, turnID)
}

func (s *Service) stopTurnRequested(req *qaRequest) bool {
	if req.stopTurnID == "" {
		return false
	}
	return s.redis.ZScore(req.ctx, RedisKeyStopTurns+req.userKey, req.stopTurnID+"!").Err() == nil
}

func (s *Service) watchTurnStop(req *qaRequest) {
	ticker := time.NewTicker(stopPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-req.ctx.Done():
			return
		case <-ticker.C:
			if s.stopTurnRequested(req) {
				req.cancel()
				return
			}
		}
	}
}

package im

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/asr"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type stopTestAdapter struct {
	attachmentTestAdapter
	replies []string
}

func (adapter *stopTestAdapter) SendReply(_ context.Context, _ *IncomingMessage, reply *ReplyMessage) error {
	adapter.replies = append(adapter.replies, reply.Content)
	return nil
}

type stopModelService struct {
	model      *stopASR
	gotModelID string
}

func (service *stopModelService) GetASRModel(_ context.Context, modelID string) (asr.ASR, error) {
	service.gotModelID = modelID
	return service.model, nil
}

var errUnexpectedStopModelCall = errors.New("unexpected non-ASR model service call")

func (*stopModelService) CreateModel(context.Context, *types.Model) error {
	return errUnexpectedStopModelCall
}

func (*stopModelService) CopyModel(context.Context, string, string) (*types.Model, error) {
	return nil, errUnexpectedStopModelCall
}

func (*stopModelService) GetModelByID(context.Context, string) (*types.Model, error) {
	return nil, errUnexpectedStopModelCall
}

func (*stopModelService) ListModels(context.Context) ([]*types.Model, error) {
	return nil, errUnexpectedStopModelCall
}

func (*stopModelService) UpdateModel(context.Context, *types.Model) error {
	return errUnexpectedStopModelCall
}

func (*stopModelService) DeleteModel(context.Context, string) error {
	return errUnexpectedStopModelCall
}

func (*stopModelService) UpdateModelCredentials(context.Context, string, *string, *string) (*types.Model, error) {
	return nil, errUnexpectedStopModelCall
}

func (*stopModelService) ClearModelCredential(context.Context, string, string) error {
	return errUnexpectedStopModelCall
}

func (*stopModelService) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return nil, errUnexpectedStopModelCall
}

func (*stopModelService) GetEmbeddingModelForTenant(context.Context, string, uint64) (embedding.Embedder, error) {
	return nil, errUnexpectedStopModelCall
}

func (*stopModelService) GetRerankModel(context.Context, string) (rerank.Reranker, error) {
	return nil, errUnexpectedStopModelCall
}

func (*stopModelService) GetChatModel(context.Context, string) (chat.Chat, error) {
	return nil, errUnexpectedStopModelCall
}

func (*stopModelService) GetVLMModel(context.Context, string) (vlm.VLM, error) {
	return nil, errUnexpectedStopModelCall
}

type stopASR struct {
	id          string
	started     chan struct{}
	returnASR   chan struct{}
	gotAudio    []byte
	gotFileName string
}

func (model *stopASR) GetModelName() string { return "stop-test-asr" }
func (model *stopASR) GetModelID() string   { return model.id }

func (model *stopASR) Transcribe(ctx context.Context, audio []byte, fileName string) (*asr.TranscriptionResult, error) {
	model.gotAudio = audio
	model.gotFileName = fileName
	close(model.started)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-model.returnASR:
		return &asr.TranscriptionResult{Text: "must not reach QA"}, nil
	}
}

func TestRemoteStopDuringTranscription(t *testing.T) {
	for _, finishImmediately := range []bool{false, true} {
		name := "cancels blocked ASR"
		if finishImmediately {
			name = "checks successful ASR at handoff"
		}
		t.Run(name, func(t *testing.T) {
			server := miniredis.RunT(t)
			workerRedis := redis.NewClient(&redis.Options{Addr: server.Addr()})
			commandRedis := redis.NewClient(&redis.Options{Addr: server.Addr()})
			t.Cleanup(func() { _ = workerRedis.Close(); _ = commandRedis.Close() })
			model := &stopASR{id: "agent-asr", started: make(chan struct{}), returnASR: make(chan struct{})}
			models := &stopModelService{model: model}
			worker := &Service{redis: workerRedis, modelService: models}
			command := &Service{redis: commandRedis, qaQueue: newQAQueue(1, 1, 1, 0, nil, nil)}
			channel := &IMChannel{ID: "channel", SessionMode: string(SessionModeThread)}
			incoming := &IncomingMessage{UserID: "user", ChatID: "chat", ThreadID: "topic"}
			userKey := makeUserKey(channel.ID, incoming.UserID, incoming.ChatID, incoming.ThreadID)
			stop := func() {
				t.Helper()
				adapter := &stopTestAdapter{}
				require.NoError(t, command.handleCommand(
					t.Context(), newStopCommand(), nil, incoming, adapter, channel, nil, nil,
				))
				require.Len(t, adapter.replies, 1)
			}
			newTurn := func() *qaRequest {
				ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
				return &qaRequest{ctx: ctx, cancel: cancel, userKey: userKey}
			}
			stop() // No turn yet: must not affect the next message.
			audio := newTurn()
			audio.msg = &IncomingMessage{MessageType: MessageTypeAudio, FileKey: "audio", FileName: "incoming.ogg"}
			audio.agent = &types.CustomAgent{Config: types.CustomAgentConfig{
				AudioUploadEnabled: true, ASRModelID: model.GetModelID(),
			}}
			const audioContent, downloadName = "RIFF\x00WAVE", "downloaded-voice.wav"
			audioAdapter := &stopTestAdapter{attachmentTestAdapter: attachmentTestAdapter{
				content: []byte(audioContent), fileName: downloadName,
			}}
			audio.adapter = audioAdapter
			worker.registerQueuedStopTurn(audio)
			done := make(chan struct{})
			go func() {
				worker.executeQARequest(audio)
				close(done)
			}()
			t.Cleanup(func() { audio.cancel(); <-done })
			select {
			case <-model.started:
			case <-audio.ctx.Done():
				t.Fatal("idle /stop cancelled the next turn before ASR")
			}
			require.Equal(t, model.GetModelID(), models.gotModelID)
			require.Equal(t, []byte(audioContent), model.gotAudio)
			require.Equal(t, downloadName, model.gotFileName)

			next := newTurn()
			t.Cleanup(next.finish)
			worker.registerQueuedStopTurn(next)
			stop()
			if finishImmediately {
				close(model.returnASR)
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("remote /stop did not abort transcription")
			}
			require.Empty(t, audioAdapter.replies)
			require.False(t, worker.stopTurnRequested(next))
			members, err := server.ZMembers(RedisKeyStopTurns + userKey)
			require.NoError(t, err)
			require.Equal(t, []string{next.stopTurnID}, members)
			stop()
			worker.registerStopTurn(next, stopTurnRunning)
			require.True(t, worker.stopTurnRequested(next), "a queued stop survives promotion")
		})
	}
}

func TestRemoteStopWhileWaitingForGlobalGate(t *testing.T) {
	server := miniredis.RunT(t)
	workerRedis := redis.NewClient(&redis.Options{Addr: server.Addr()})
	commandRedis := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = workerRedis.Close(); _ = commandRedis.Close() })
	worker := &Service{redis: workerRedis}
	command := &Service{redis: commandRedis, qaQueue: newQAQueue(1, 1, 1, 0, nil, nil)}
	var executed []string
	worker.qaQueue = newQAQueue(1, 2, 2, 1, func(req *qaRequest) {
		executed = append(executed, req.stopTurnID)
		req.finish()
	}, workerRedis)
	require.NoError(t, server.Set(RedisKeyGlobalGate, "1"))

	const userKey = "channel:user:chat"
	newTurn := func() *qaRequest {
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		req := &qaRequest{ctx: ctx, cancel: cancel, userKey: userKey, msg: &IncomingMessage{UserID: "user"}}
		worker.registerQueuedStopTurn(req)
		_, err := worker.qaQueue.Enqueue(req)
		require.NoError(t, err)
		return req
	}
	now := time.Now()
	server.SetTime(now)
	first := newTurn()
	server.SetTime(now.Add(time.Millisecond))
	next := newTurn()
	worker.qaQueue.Stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.qaQueue.runWorker(0)
	}()
	t.Cleanup(func() { first.cancel(); next.cancel(); <-done })

	require.Eventually(t, func() bool { return server.TTL(RedisKeyGlobalGate) > 0 }, 3*time.Second, 10*time.Millisecond,
		"the first turn must encounter the saturated gate before /stop")
	ctx := t.Context()
	keys := stopTurnKeys(userKey)
	require.Positive(t, workerRedis.ZScore(ctx, keys[0], first.stopTurnID).Val(), "gate-waiting turn stays queued")
	userCounter := RedisKeyQueueUser + userKey
	require.Equal(t, "2", workerRedis.Get(ctx, userCounter).Val())

	command.stopCurrentTurn(ctx, userKey)
	require.Eventually(t, func() bool {
		return worker.qaQueue.Metrics().Depth == 0
	}, 3*time.Second, 10*time.Millisecond, "the worker must move to the next turn while the gate is still full")
	require.ErrorIs(t, first.ctx.Err(), context.Canceled)
	require.NoError(t, next.ctx.Err())
	require.Equal(t, []string{next.stopTurnID}, workerRedis.ZRange(ctx, keys[0], 0, -1).Val())
	require.Equal(t, []string{next.stopTurnID}, workerRedis.ZRange(ctx, keys[1], 0, -1).Val())
	require.Equal(t, "1", workerRedis.Get(ctx, userCounter).Val())
	require.Equal(t, "1", workerRedis.Get(ctx, RedisKeyGlobalGate).Val())

	require.NoError(t, commandRedis.Decr(ctx, RedisKeyGlobalGate).Err())
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the next turn did not run after a slot opened")
	}
	require.Equal(t, []string{next.stopTurnID}, executed)
	require.Zero(t, workerRedis.Exists(ctx, keys...).Val())
	require.Equal(t, "0", workerRedis.Get(ctx, userCounter).Val())
	require.Equal(t, "0", workerRedis.Get(ctx, RedisKeyGlobalGate).Val())
}

func TestRemoteStopLeaseExpiresCrashedTurnsWithoutReorderingLiveTurns(t *testing.T) {
	server := miniredis.RunT(t)
	workerRedis := redis.NewClient(&redis.Options{Addr: server.Addr()})
	commandRedis := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = workerRedis.Close(); _ = commandRedis.Close() })
	worker := &Service{redis: workerRedis}
	command := &Service{redis: commandRedis, qaQueue: newQAQueue(1, 1, 1, 0, nil, nil)}
	const userKey = "channel:user:chat"
	keys := stopTurnKeys(userKey)
	now := time.Now()
	advance := func(duration time.Duration) {
		now = now.Add(duration)
		server.SetTime(now)
		server.FastForward(duration)
	}
	newTurn := func(running bool) *qaRequest {
		ctx, cancel := context.WithCancel(t.Context())
		req := &qaRequest{ctx: ctx, cancel: cancel, userKey: userKey}
		worker.registerQueuedStopTurn(req)
		t.Cleanup(req.finish)
		if running {
			worker.registerStopTurn(req, stopTurnRunning)
		}
		advance(time.Millisecond)
		return req
	}
	advance(0)
	firstRunning := newTurn(true)
	latestRunning := newTurn(true)
	crashedRunning := newTurn(true)
	firstQueued := newTurn(false)
	latestQueued := newTurn(false)
	firstScore, err := workerRedis.ZScore(t.Context(), keys[0], firstRunning.stopTurnID).Result()
	require.NoError(t, err)
	for range 4 {
		advance(stopTurnRenewInterval)
		for _, live := range []*qaRequest{latestQueued, firstRunning, firstQueued, latestRunning} {
			require.NoError(t, worker.renewStopTurn(live))
		}
	}
	require.NoError(t, worker.renewStopTurn(crashedRunning))
	require.ErrorIs(t, workerRedis.ZScore(t.Context(), keys[0], crashedRunning.stopTurnID).Err(), redis.Nil)
	require.Equal(t, firstScore, workerRedis.ZScore(t.Context(), keys[0], firstRunning.stopTurnID).Val())
	for _, expected := range []*qaRequest{latestRunning, firstRunning, firstQueued, latestQueued} {
		command.stopCurrentTurn(t.Context(), userKey)
		require.True(t, worker.stopTurnRequested(expected))
		require.NoError(t, worker.renewStopTurn(expected))
		require.True(t, worker.stopTurnRequested(expected), "renewal preserves the stop signal")
		expected.finish()
	}
	require.Zero(t, workerRedis.Exists(t.Context(), keys...).Val())
}

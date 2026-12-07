//go:build go1.23

package agent

import (
	"context"
	"errors"
	"iter"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/llm"
)

// StreamSeq 返回流式文本块迭代器（Go 1.23+ range-over-func 风格）。
//
// 用法:
//
//	for chunk, err := range agent.StreamSeq(ctx, UserMessage("hi")) {
//	    if err != nil { return err }
//	    fmt.Print(chunk.Content)
//	}
//
// 调用方提前 break 时会自动取消下游上下文并排空通道，避免 goroutine 泄漏。
// 若需同时消费 tool_call / tool_result 等完整事件，请使用 EventsSeq。
func (a *ReActAgent) StreamSeq(ctx context.Context, input Message) iter.Seq2[llm.Chunk, error] {
	return func(yield func(llm.Chunk, error) bool) {
		subCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		ch, err := a.StreamRun(subCtx, input)
		if err != nil {
			yield(llm.Chunk{}, err)
			return
		}
		for event := range ch {
			switch event.Type {
			case StreamEventError:
				yield(llm.Chunk{}, errors.New(event.Content))
				return
			case StreamEventComplete:
				yield(llm.Chunk{Done: true}, nil)
				return
			case StreamEventToken, StreamEventThought:
				if !yield(llm.Chunk{Content: event.Content}, nil) {
					cancel()
					return
				}
			}
		}
	}
}

// EventsSeq 返回全事件流迭代器（Go 1.23+ range-over-func 风格）。
//
// 与 StreamSeq 仅产出文本 Chunk 不同，EventsSeq 完整透传 ReAct 循环中的全部事件
// （token / thought / tool_call / tool_result / complete），遇到 StreamEventError
// 时通过第二返回值传递 error。调用方提前 break 会自动取消子上下文避免泄漏。
func (a *ReActAgent) EventsSeq(ctx context.Context, input Message) iter.Seq2[StreamEvent, error] {
	return agentEventsSeq(ctx, a, input)
}

// StreamSeq 委托给内部 ReActAgent，使 NewAgent 返回的 *CapabilityAgent 同样支持 Go 1.23+ range-over-func。
func (c *CapabilityAgent) StreamSeq(ctx context.Context, input Message) iter.Seq2[llm.Chunk, error] {
	return c.inner.StreamSeq(ctx, input)
}

// EventsSeq 委托给内部 ReActAgent，使 NewAgent 返回的 *CapabilityAgent 同样支持全事件流迭代器。
func (c *CapabilityAgent) EventsSeq(ctx context.Context, input Message) iter.Seq2[StreamEvent, error] {
	return c.inner.EventsSeq(ctx, input)
}

// EventsSeqMessages 支持携带完整多轮历史消息的全事件流迭代器。
func (a *ReActAgent) EventsSeqMessages(ctx context.Context, messages []Message) iter.Seq2[StreamEvent, error] {
	return agentEventsSeqMessages(ctx, a, messages)
}

// EventsSeqMessages 委托给内部 ReActAgent，支持携带完整多轮历史消息的全事件流迭代器。
func (c *CapabilityAgent) EventsSeqMessages(ctx context.Context, messages []Message) iter.Seq2[StreamEvent, error] {
	return c.inner.EventsSeqMessages(ctx, messages)
}

type multiTurnStreamAgent interface {
	StreamRunMessages(ctx context.Context, messages []Message) (<-chan StreamEvent, error)
}

// agentEventsSeq 为任意实现 Agent 接口的对象提供统一的全事件流迭代器。
func agentEventsSeq(ctx context.Context, a Agent, input Message) iter.Seq2[StreamEvent, error] {
	return func(yield func(StreamEvent, error) bool) {
		subCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		ch, err := a.StreamRun(subCtx, input)
		if err != nil {
			yield(StreamEvent{}, err)
			return
		}
		for event := range ch {
			if event.Type == StreamEventError {
				yield(event, errors.New(event.Content))
				return
			}
			if !yield(event, nil) {
				cancel()
				return
			}
		}
	}
}

func agentEventsSeqMessages(ctx context.Context, a Agent, messages []Message) iter.Seq2[StreamEvent, error] {
	mt, ok := a.(multiTurnStreamAgent)
	if !ok {
		return agentEventsSeq(ctx, a, lastUserOrLastMessage(messages))
	}
	return func(yield func(StreamEvent, error) bool) {
		subCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		ch, err := mt.StreamRunMessages(subCtx, messages)
		if err != nil {
			yield(StreamEvent{}, err)
			return
		}
		for event := range ch {
			if event.Type == StreamEventError {
				yield(event, errors.New(event.Content))
				return
			}
			if !yield(event, nil) {
				cancel()
				return
			}
		}
	}
}

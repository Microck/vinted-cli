package cli

import (
	"time"

	"github.com/Microck/vinted-cli/internal/throttle"
)

// UseThrottleClock runs the request gate on c until the returned func
// restores the real clock, so tests check pacing without sleeping.
func UseThrottleClock(c throttle.Clock) (restore func()) {
	prev := throttleClock
	throttleClock = c
	return func() { throttleClock = prev }
}

// UseEngineCheckTick makes a running MCP server check the engine every tick.
func UseEngineCheckTick(tick time.Duration) (restore func()) {
	prev := engineCheckTick
	engineCheckTick = tick
	return func() { engineCheckTick = prev }
}

// UseChatPoll lowers the `chat open --interval` floor until restored.
func UseChatPoll(floor time.Duration) (restore func()) {
	prev := minChatPoll
	minChatPoll = floor
	return func() { minChatPoll = prev }
}

// UsePromptTerminal makes the login's renewal prompt see a terminal (or not).
func UsePromptTerminal(tty bool) (restore func()) {
	prev := promptTerminal
	promptTerminal = func(*App) bool { return tty }
	return func() { promptTerminal = prev }
}

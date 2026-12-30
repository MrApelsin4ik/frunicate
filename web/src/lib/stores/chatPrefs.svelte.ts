// Per-device display preference for the chat list -- whether conference
// chats also show up under the "Все" folder, or only under "С конференций".
// A display filter, not account data, so plain localStorage (like
// notificationPrefs) rather than a round-trip through /api/me/settings.
const KEY = 'p2pcalls:show-conference-in-all'
const SEND_KEY = 'p2pcalls:composer-send-key'
const DOUBLE_CLICK_KEY = 'p2pcalls:message-double-click'
const QUICK_REACTION_KEY = 'p2pcalls:quick-reaction-emoji'
const RECORD_GESTURE_KEY = 'p2pcalls:record-gesture'
const DELETE_SCOPE_KEY = 'p2pcalls:default-delete-scope'

// AG: 'enter-ctrl-newline' is a 4th mode -- distinct from 'ctrl-enter'
// (which is the opposite: plain Enter is a newline, Ctrl+Enter sends).
// Here Enter always sends *unless* Ctrl/Cmd is held, in which case it's a
// newline instead.
export type SendKeyMode = 'enter' | 'ctrl-enter' | 'shift-enter' | 'enter-ctrl-newline'
export type RecordGesture = 'hold' | 'tap'
export type DoubleClickAction = 'reply' | 'react'
// F: which option the "delete message(s)/clear history" confirm modal
// pre-selects -- still changeable per-action in the modal itself, this is
// only the default. Per spec, defaults to 'everyone'.
export type DeleteScope = 'everyone' | 'me'

function readSendKey(): SendKeyMode {
  const v = localStorage.getItem(SEND_KEY)
  return v === 'ctrl-enter' || v === 'shift-enter' || v === 'enter-ctrl-newline' ? v : 'enter'
}

class ChatPrefs {
  showConferenceInAll = $state(localStorage.getItem(KEY) === 'true')
  // 'enter': Enter sends, Shift+Enter is a newline (default, matches most
  // chat apps). 'ctrl-enter': plain Enter is a newline, Ctrl/Cmd+Enter sends
  // -- for people who paste/write multi-line messages often. 'shift-enter':
  // plain Enter is a newline, Shift+Enter sends.
  sendKey = $state<SendKeyMode>(readSendKey())
  // What double-clicking a message bubble does -- start a reply, or drop
  // the quick reaction on it. Swiping a message always replies, regardless
  // of this setting (see ChatView's swipe handling).
  doubleClickAction = $state<DoubleClickAction>(localStorage.getItem(DOUBLE_CLICK_KEY) === 'react' ? 'react' : 'reply')
  quickReactionEmoji = $state(localStorage.getItem(QUICK_REACTION_KEY) || '👍')
  recordGesture = $state<RecordGesture>(localStorage.getItem(RECORD_GESTURE_KEY) === 'tap' ? 'tap' : 'hold')
  defaultDeleteScope = $state<DeleteScope>(localStorage.getItem(DELETE_SCOPE_KEY) === 'me' ? 'me' : 'everyone')

  set(value: boolean) {
    this.showConferenceInAll = value
    localStorage.setItem(KEY, String(value))
  }

  setSendKey(value: SendKeyMode) {
    this.sendKey = value
    localStorage.setItem(SEND_KEY, value)
  }

  setDoubleClickAction(value: DoubleClickAction) {
    this.doubleClickAction = value
    localStorage.setItem(DOUBLE_CLICK_KEY, value)
  }

  setQuickReactionEmoji(value: string) {
    this.quickReactionEmoji = value
    localStorage.setItem(QUICK_REACTION_KEY, value)
  }

  setRecordGesture(value: RecordGesture) {
    this.recordGesture = value
    localStorage.setItem(RECORD_GESTURE_KEY, value)
  }

  setDefaultDeleteScope(value: DeleteScope) {
    this.defaultDeleteScope = value
    localStorage.setItem(DELETE_SCOPE_KEY, value)
  }
}

export const chatPrefs = new ChatPrefs()

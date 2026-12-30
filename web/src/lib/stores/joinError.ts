// Carries a failed-join error message (e.g. "комната не найдена") across
// the navigation back to JoinView. A room-not-found error left the user
// stranded on CallView's near-empty call shell (self tile + controls) with
// only a small, easy-to-miss error line -- indistinguishable at a glance
// from "I'm alone in a room that just happens to be empty". Bouncing back
// to the join screen with the error surfaced there is unambiguous instead.
let pending: string | undefined

export function setJoinError(message: string) {
  pending = message
}

export function consumeJoinError(): string | undefined {
  const msg = pending
  pending = undefined
  return msg
}

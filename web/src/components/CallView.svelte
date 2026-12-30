<script lang="ts">
  import { androidRequest, isAndroidApp } from '../lib/android'
  import AppMenuButton from './AppMenuButton.svelte'
  import AppHeader from './AppHeader.svelte'
  import { onDestroy, onMount } from 'svelte'
  import { SvelteMap } from 'svelte/reactivity'
  import { authStore } from '../lib/stores/auth.svelte'
  import { mediaSettings, rnnoiseAppliesTo, type CameraFacing, type MediaSettings } from '../lib/stores/mediaSettings.svelte'
  import { router } from '../lib/stores/router.svelte'
  import { createLocalAudioPipeline, type LocalAudioPipeline } from '../lib/audio/localPipeline'
  import { getSharedAudioContext } from '../lib/audio/context'
  import { watchSpeaking } from '../lib/audio/speaking'
  import { MeshCall, type MeshCallHandlers } from '../lib/webrtc/mesh'
  import type { VideoRole } from '../lib/webrtc/signaling'
  import { consumeRoomCreated, getRoomMeta, isRoomCreated, clearRoomMeta } from '../lib/stores/roomCreation'
  import { setJoinError } from '../lib/stores/joinError'
  import { audioUnblock } from '../lib/stores/audioUnblock.svelte'
  import { chatStore } from '../lib/stores/chat.svelte'
  import { directCallStore } from '../lib/stores/incomingCall.svelte'
  import type { CaptureSource } from '../lib/conference/archive'
  import ConferenceRecorder from './ConferenceRecorder.svelte'
  import ConferenceShare from './ConferenceShare.svelte'
  import ScreenQualityModal from './ScreenQualityModal.svelte'
  import { toastStore } from '../lib/stores/toast.svelte'
  import ParticipantTile from './ParticipantTile.svelte'
  import PreJoinModal from './PreJoinModal.svelte'
  import Avatar from './Avatar.svelte'
  import Icon from './Icon.svelte'
  import ChatView from './ChatView.svelte'
  import { captureScreen, SCREEN_SHARE } from '../lib/conference/screen'
  import { formatBitrate, type QualityOption } from '../lib/conference/p2pQuality'
  import ConferenceBroadcast from './ConferenceBroadcast.svelte'
  import ConferenceBroadcastPlayer from './ConferenceBroadcastPlayer.svelte'
  import type { BroadcastPlayer, BroadcastStream } from '../lib/conference/broadcast'
  import ConferenceMediaSettings from './ConferenceMediaSettings.svelte'
  import EmojiPicker from './EmojiPicker.svelte'
  import { recentEmoji } from '../lib/stores/recentEmoji.svelte'
  import ConferencePermissions from './ConferencePermissions.svelte'
  import { conferencePolicyAPI, conferenceRight, conferencePermissions, type ConferencePolicy,
    type ConferenceSettings } from '../lib/conference/policy'
  import { cameraLimits, cameraPermission, conferenceFacing, loadCameraBackground, openConferenceCamera,
    rememberConferenceFacing, saveCameraBackground, type CameraBackground, type CameraPreferences } from '../lib/media/camera'

  let { roomCode }: { roomCode: string } = $props()

  // Distinguishes a plain 1:1 call (started via the phone button, or
  // answering one) from an explicit multi-party conference room -- a call
  // shows a plain call screen with no layout/grid chrome, and leaving
  // either kind returns to wherever it was started from instead of always
  // landing on the home screen.
  const roomMeta = getRoomMeta(roomCode)
  const isCall = roomMeta.kind === 'call'
  const callId = roomMeta.kind === 'call' ? roomMeta.callId : undefined
  let disposed = false
  function returnHome() {
    router.navigate(roomMeta.returnTo)
  }

  let chatPanelOpen = $state(false)
  let shareOpen = $state(false)

  onMount(() => {
    if (!chatStore.chatsLoaded) void chatStore.loadChats()
    if (!isCall) {
      void chatStore.openConferenceChat(roomCode).catch(() => {})
    } else {
      joining = true
      const name = authStore.user?.displayName || authStore.user?.username || ''
      void startCall({ name, micEnabled: mediaSettings.value.micEnabledDefault })
    }
  })

  const conferenceChat = $derived(
    chatStore.chats.find((c) => c.type === 'conference' && c.conferenceRoomCode === roomCode),
  )
  const conferenceChatUnread = $derived(conferenceChat?.unreadCount ?? 0)

  interface ParticipantState {
    id: string
    username: string
    displayName: string
    avatar?: string
    audioTrack?: MediaStreamTrack
    cameraTrack?: MediaStreamTrack
    screenTrack?: MediaStreamTrack
    connectionState: RTCPeerConnectionState
    candidateType: 'p2p' | 'relay' | 'unknown'
    speaking: boolean
  }

  // 'self' | participant id -- a tile id used to order/select tiles across
  // both layout modes uniformly, self included.
  type TileId = string

  let participants = new SvelteMap<string, ParticipantState>()
  let selfMuted = $state(false)
  let cameraOn = $state(false)
  let screenSharing = $state(false)
  let screenPending = $state(false)
  let nativeScreenAvailable = $state(false)
  let nativeScreenRequested = false
  let localParticipantId = $state('')
  let screenPoll: ReturnType<typeof setTimeout> | undefined
  let nativeRecordingTrack = $state<MediaStreamTrack>()
  let currentForceRelay = $state(mediaSettings.value.forceRelay)
  let meshDisplayName = ''
  let cameraPending = $state(false)
  let mobileCamera = $state(false)
  let cameraFacing = $state<CameraFacing>(conferenceFacing())
  let cameraBackground = $state<CameraBackground>(loadCameraBackground(authStore.user?.username ?? ''))
  let conferencePolicy = $state<ConferencePolicy>()
  const activeTitle = $derived(conferencePolicy?.title || conferenceChat?.title)
  // Screen-share quality picker (P2P broadcast): measurement is a hint, the
  // policy ceiling is the rule.
  let screenQualityOpen = $state(false)
  let serverEgressMbps = $state(0)
  const conferenceTitle = $derived(activeTitle === 'Конференция ' + roomCode ? undefined : activeTitle)
  let permissionsOpen = $state(false)
  let videoSuppressed = $state(false)
  let mayUseMic = $derived(!conferencePolicy || !!(conferencePolicy.rights & conferenceRight.microphone))
  let mayUseCamera = $derived(!conferencePolicy || !!(conferencePolicy.rights & conferenceRight.camera))
  let mayShareScreen = $derived(!conferencePolicy || !!(conferencePolicy.rights & conferenceRight.screen))
  let mayWriteChat = $derived(!conferencePolicy || !!(conferencePolicy.rights & conferenceRight.chat))
  const participantNames = $derived(Object.fromEntries([...participants.values()].map(p => [p.username, p.displayName])))

  async function savePermissions(settings: ConferenceSettings) {
    conferencePolicy = await conferencePolicyAPI.save(roomCode, settings)
  }

  async function renameConference(title: string) {
    conferencePolicy = await conferencePolicyAPI.rename(roomCode, title)
    return conferencePolicy.title
  }

  async function setParticipantRights(username: string, rights: number | null) {
    conferencePolicy = await conferencePolicyAPI.participant(roomCode, username, rights)
  }

  function toggleParticipantRight(username: string, right: number) {
    const current = conferencePolicy?.members?.[username]
    if (!current) return
    void setParticipantRights(username, current.rights ^ right).catch((error) => {
      toastStore.show({ title: error instanceof Error ? error.message : 'Не удалось изменить права' })
    })
  }
  let mediaSettingsOpen = $state(false)
  let conferenceRnnoise = $state<boolean>()

  let modeModalOpen = $state(false)
  let switchState = $state<'idle' | 'switching' | 'success' | 'failed'>('idle')
  let switchFailedRevertedTo = $state<'p2p' | 'relay' | null>(null)
  let localCameraEl: HTMLVideoElement | undefined = $state()
  let localScreenEl: HTMLVideoElement | undefined = $state()
  // Only flips once the room join is actually confirmed (onSelfJoined) --
  // flipping it as soon as the pre-join modal is confirmed briefly exposed
  // the empty call shell (header, connecting spinner, controls) behind the
  // modal for every failure case (room not found, mic denied), before the
  // error bounced the user back to JoinView. Failures now never get that
  // far: the modal stays up (with a "Подключение…" state) until success or
  // redirect.
  let preJoinDone = $state(false)
  let joining = $state(false)

  // Layout: grid (equal tiles) vs sidebar (one large "main" tile + a strip
  // of the rest). manualOrder is shared between both modes so reordering
  // in one carries over to the other. In auto mode the main tile follows
  // whoever's sharing their screen, else whoever's talking (sticky --
  // doesn't flicker back to nobody during pauses). In manual mode, drag to
  // reorder and click a tile to make it the main one.
  let layoutMode = $state<'grid' | 'sidebar'>('grid')
  let autoMode = $state(true)
  let manualOrder = $state<TileId[]>(['self'])
  let manualMainId = $state<TileId | null>(null)
  let fullscreenOn = $state(false)
  let touchChromeVisible = $state(false)
  let draggedId: TileId | null = $state(null)
  let lastSpeakerId = $state<TileId>('self')

  // Fullscreen chrome (side strip + expand/collapse button) reveal --
  // driven from raw cursor coordinates rather than CSS :hover on the tiny
  // target elements themselves, which was unreliable: once revealed, the
  // button's own pointer-events:auto made it the hover target instead of
  // the zone that revealed it, and small timing/pixel differences at that
  // handoff could flicker the button in and out from under the cursor
  // right as it was clicked. A generous, fixed-size zone measured from the
  // container avoids that interdependency entirely, and a short hide delay
  // (not an instant cutoff) gives enough time to actually reach and click.
  // Wider on the left -- the revealed strip itself is 220px, so the zone
  // needs to comfortably cover its full width or moving the cursor onto
  // its far edge (e.g. a volume slider) would start the hide countdown
  // while still in use.
  const LEFT_REVEAL_ZONE = 280
  const BUTTON_REVEAL_ZONE = 160
  let cursorNearLeft = $state(false)
  let cursorNearButton = $state(false)
  let revealHideTimer = 0
  let fullscreenTileId = $state<TileId>()

  function onFullscreenPointerMove(e: MouseEvent) {
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
    const x = e.clientX - rect.left
    const y = e.clientY - rect.top
    const nearLeft = x < LEFT_REVEAL_ZONE
    const nearButton = x > rect.width - BUTTON_REVEAL_ZONE && y < BUTTON_REVEAL_ZONE
    clearTimeout(revealHideTimer)
    if (nearLeft || nearButton) {
      cursorNearLeft = nearLeft
      cursorNearButton = nearButton
    } else {
      revealHideTimer = window.setTimeout(() => {
        cursorNearLeft = false
        cursorNearButton = false
      }, 400)
    }
  }

  function onFullscreenPointerLeave() {
    clearTimeout(revealHideTimer)
    cursorNearLeft = false
    cursorNearButton = false
  }

  function setFullscreen(on: boolean) {
    fullscreenOn = on
    if (on) {
      chatPanelOpen = false
    } else {
      touchChromeVisible = false
      fullscreenTileId = undefined
      clearTimeout(revealHideTimer)
      cursorNearLeft = false
      cursorNearButton = false
    }
  }

  $effect(() => {
    const present = new Set<TileId>(['self', ...participants.keys()])
    const next = manualOrder.filter((id) => present.has(id))
    for (const id of present) if (!next.includes(id)) next.push(id)
    if (next.length !== manualOrder.length || next.some((id, i) => id !== manualOrder[i])) {
      manualOrder = next
    }
  })

  $effect(() => {
    const speakingIds: TileId[] = []
    if (selfSpeaking) speakingIds.push('self')
    for (const p of participants.values()) if (p.speaking) speakingIds.push(p.id)
    if (speakingIds.length > 0 && !speakingIds.includes(lastSpeakerId)) {
      lastSpeakerId = speakingIds[0]
    }
  })

  const autoMainId = $derived.by((): TileId => {
    for (const p of participants.values()) if (p.screenTrack) return p.id
    if (screenSharing) return 'self'
    return lastSpeakerId
  })

  const effectiveMainId = $derived.by((): TileId => {
    if (autoMode) return autoMainId
    if (manualMainId && manualOrder.includes(manualMainId)) return manualMainId
    return manualOrder[0] ?? 'self'
  })

  const orderedTiles = $derived.by(() => {
    const main = fullscreenTileId && manualOrder.includes(fullscreenTileId) ? fullscreenTileId : effectiveMainId
    const rest = manualOrder.filter((id) => id !== main)
    return { main, rest, all: [main, ...rest] }
  })

  function onTileDragStart(id: TileId, e: DragEvent) {
    if (autoMode) return
    draggedId = id
    // Firefox refuses to start a drag at all unless dataTransfer carries
    // data -- the actual payload is tracked via draggedId above, this just
    // satisfies that requirement.
    e.dataTransfer?.setData('text/plain', id)
  }
  function onTileDrop(targetId: TileId) {
    if (!draggedId || draggedId === targetId) return
    const from = manualOrder.indexOf(draggedId)
    const to = manualOrder.indexOf(targetId)
    if (from === -1 || to === -1) return
    const next = [...manualOrder]
    next.splice(from, 1)
    next.splice(to, 0, draggedId)
    manualOrder = next
    draggedId = null
  }
  let compactCall = $state(false)
  let controlsVisible = $state(true)
  let controlsTimer = 0
  let participantMenu = $state<{ id: string; x: number; y: number }>()
  let holdTimer = 0
  let holdOrigin: { id: number; x: number; y: number } | undefined
  let callGesture: { id: number; x: number; y: number; started: number } | undefined
  let suppressTileClick = 0
  const menuPeer = $derived(participantMenu ? participants.get(participantMenu.id) : undefined)

  onMount(() => {
    const query = window.matchMedia('(max-width: 640px) and (orientation: portrait)')
    const touch = window.matchMedia('(pointer: coarse)')
    const update = () => {
      compactCall = query.matches
      mobileCamera = touch.matches
    }
    update()
    query.addEventListener('change', update)
    touch.addEventListener('change', update)
    return () => {
      query.removeEventListener('change', update)
      touch.removeEventListener('change', update)
    }
  })

  function showControls() {
    controlsVisible = true
    clearTimeout(controlsTimer)
    if (!fullscreenOn || moreMenuOpen || participantMenu || chatPanelOpen) return
    controlsTimer = window.setTimeout(() => {
      controlsVisible = false
      touchChromeVisible = false
    }, 4000)
  }

  $effect(() => {
    void fullscreenOn
    void moreMenuOpen
    void participantMenu
    void chatPanelOpen
    showControls()
    return () => clearTimeout(controlsTimer)
  })

  function selectMain(id: TileId, size: 'normal' | 'large') {
    if (Date.now() < suppressTileClick || participantMenu) return
    if (compactCall) {
      if (fullscreenOn && size === 'large') return
      fullscreenTileId = id
      setFullscreen(true)
      return
    }
    if (!autoMode) manualMainId = id
  }

  function openParticipantMenu(id: string, x: number, y: number) {
    if (!participants.has(id)) return
    const width = Math.min(250, window.innerWidth - 16)
    participantMenu = {
      id,
      x: Math.max(8, Math.min(x, window.innerWidth - width - 8)),
      y: Math.max(8, Math.min(y, window.innerHeight - (conferencePolicy?.limited && conferencePolicy.canManage ? 190 : 138))),
    }
  }

  function onTileContext(event: MouseEvent, id: string) {
    event.preventDefault()
    event.stopPropagation()
    openParticipantMenu(id, event.clientX, event.clientY)
  }

  function onTileHold(event: PointerEvent, id: string) {
    if (event.pointerType !== 'touch' || (event.target as Element).closest('button')) return
    clearTileHold()
    const { pointerId, clientX, clientY } = event
    holdOrigin = { id: pointerId, x: clientX, y: clientY }
    holdTimer = window.setTimeout(() => {
      suppressTileClick = Date.now() + 800
      openParticipantMenu(id, clientX, clientY)
    }, 480)
  }

  function clearTileHold() {
    clearTimeout(holdTimer)
    holdOrigin = undefined
  }

  function onCallPointerDown(event: PointerEvent) {
    if (event.pointerType === 'touch' && fullscreenOn &&
      event.target instanceof Element && event.target.closest('.sidebar-layout.fullscreen') &&
      !event.target.closest('button')) {
      callGesture = { id: event.pointerId, x: event.clientX, y: event.clientY, started: Date.now() }
    }
  }

  function onCallPointerMove(event: PointerEvent) {
    if (holdOrigin?.id === event.pointerId &&
      Math.hypot(holdOrigin.x - event.clientX, holdOrigin.y - event.clientY) > 9) clearTileHold()
    if (fullscreenOn && event.pointerType === 'mouse') showControls()
  }

  function onCallPointerUp(event: PointerEvent) {
    if (holdOrigin?.id === event.pointerId) clearTileHold()
    const swipe = callGesture
    callGesture = undefined
    if (event.type !== 'pointerup' || !swipe || swipe.id !== event.pointerId) return
    const dy = event.clientY - swipe.y
    const dx = event.clientX - swipe.x
    if (!participantMenu && Math.hypot(dx, dy) < 9 && Date.now() - swipe.started < 400) {
      suppressTileClick = Date.now() + 450
      touchChromeVisible = true
      showControls()
      return
    }
    if (Math.abs(dy) < 40 || Math.abs(dy) <= Math.abs(dx)) return
    suppressTileClick = Date.now() + 450
    if (dy < 0) showControls()
    else {
      clearTimeout(controlsTimer)
      controlsVisible = false
      touchChromeVisible = false
    }
  }

  function pinParticipant(id: string) {
    const wasPinned = !autoMode && manualMainId === id && layoutMode === 'sidebar'
    autoMode = wasPinned
    manualMainId = wasPinned ? null : id
    if (!wasPinned) layoutMode = 'sidebar'
    participantMenu = undefined
  }

  let pipeline = $state.raw<LocalAudioPipeline>()
  let micPending = $state(false)
  let mesh: MeshCall | undefined
  let selfSpeaking = $state(false)
  let stopSelfSpeaking: (() => void) | undefined
  // True until we've either caught up with everyone who was already in the
  // room, or confirmed nobody was -- otherwise the call screen appears with
  // an empty grid while ICE is still negotiating, reading as "nobody's
  // here" instead of "still connecting".
  let connecting = $state(true)
  let pendingInitialPeerIds = new Set<string>()
  let connectingTimeoutId = 0

  function finishConnecting() {
    connecting = false
    clearTimeout(connectingTimeoutId)
  }

  function checkConnectingDone() {
    if (connecting && pendingInitialPeerIds.size === 0) finishConnecting()
  }

  let cameraStream: MediaStream | undefined = $state()
  let cameraInput: MediaStream | undefined
  let stopCameraEffect: (() => void) | undefined
  let screenStream: MediaStream | undefined = $state()
  let recorder = $state<ConferenceRecorder>()
  let broadcast = $state<ConferenceBroadcast>()
  let broadcasts = $state<BroadcastStream[]>([])
  let players = $state<BroadcastPlayer[]>([])
  let broadcastSources = $state<CaptureSource[]>([])
  let capturing = $state(false)
  let receiveVideo = $state(true)

  function setVideoReception(enabled: boolean) {
    receiveVideo = enabled
    mesh?.setVideoReception(enabled)
  }

  const recordingSources = $derived.by(() => {
    const sources: CaptureSource[] = [...broadcastSources]
    if (!preJoinDone || isCall) return sources
    function add(id: string, username: string, kind: CaptureSource['kind'], track?: MediaStreamTrack) {
      if (track) sources.push({ key: id + '/' + kind, username, kind, tracks: [track] })
    }
    const self = authStore.user!.username
    add('self', self, 'audio', pipeline?.stream.getAudioTracks()[0])
    add('self', self, 'camera', cameraStream?.getVideoTracks()[0])
    add('self', self, 'screen', screenStream?.getVideoTracks()[0] ?? nativeRecordingTrack)
    for (const peer of participants.values()) {
      add(peer.id, peer.username, 'audio', peer.audioTrack)
      add(peer.id, peer.username, 'camera', peer.cameraTrack)
      add(peer.id, peer.username, 'screen', peer.screenTrack)
    }
    return sources
  })

  $effect(() => {
    const monitor = isAndroidApp && screenSharing && capturing
    mesh?.monitorOwnScreen(monitor)
  })

  $effect(() => {
    if (localCameraEl && cameraStream) localCameraEl.srcObject = cameraStream
  })
  $effect(() => {
    if (localScreenEl && screenStream) localScreenEl.srcObject = screenStream
  })
  $effect(() => {
    pipeline?.setGain(mediaSettings.value.micGain)
  })

  function updateParticipant(id: string, patch: Partial<ParticipantState>) {
    const p = participants.get(id)
    if (p) participants.set(id, { ...p, ...patch })
  }

  // Aggregate connection mode across every peer -- P2P only if ALL links
  // are direct, relay if ANY is, mixed if it's a blend (mesh means each
  // link negotiates independently, so with 3+ people this can genuinely
  // differ per pair).
  const connectionMode = $derived.by(() => {
    const types = [...participants.values()].map((p) => p.candidateType).filter((t) => t !== 'unknown')
    if (types.length === 0) return 'unknown'
    if (types.every((t) => t === 'p2p')) return 'p2p'
    if (types.every((t) => t === 'relay')) return 'relay'
    return 'mixed'
  })

  function buildHandlers(): MeshCallHandlers {
    return {
      onPolicy: (policy) => {
        conferencePolicy = policy
        if (policy.limited && !policy.canManage) permissionsOpen = false
        if (!(policy.rights & conferenceRight.microphone)) setMuted(true)
        if (!(policy.rights & conferenceRight.camera)) releaseCamera()
        if (!(policy.rights & conferenceRight.screen)) stopScreenSharing()
      },
      onVideoSuppressed: (suppressed) => {
        videoSuppressed = suppressed
        if (suppressed && nativeScreenRequested) stopScreenSharing()
      },
      onLocalScreenTrack: (track) => { nativeRecordingTrack = track },
      onSelfJoined: (selfId, initialParticipantIds) => {
        localParticipantId = selfId
        preJoinDone = true
        joining = false
        if (initialParticipantIds.length === 0) {
          finishConnecting()
          return
        }
        pendingInitialPeerIds = new Set(initialParticipantIds)
        connectingTimeoutId = window.setTimeout(finishConnecting, 15000)
      },
      onParticipantJoined: (p) => {
        participants.set(p.id, { ...p, connectionState: 'new', candidateType: 'unknown', speaking: false })
        // Someone who already has a hand raised when we join sends it in the
        // participant list, so a late joiner still sees it.
        if (p.hand) raisedHands = { ...raisedHands, [p.id]: true }
      },
      onParticipantLeft: (id) => {
        participants.delete(id)
        if (raisedHands[id]) {
          const next = { ...raisedHands }
          delete next[id]
          raisedHands = next
        }
        if (participantMenu?.id === id) participantMenu = undefined
        pendingInitialPeerIds.delete(id)
        checkConnectingDone()
      },
      onReaction: (from, emoji) => showReaction(from, emoji),
      onHand: (from, raised) => { raisedHands = { ...raisedHands, [from]: raised } },
      onParticipantAudioTrack: (id, track) => updateParticipant(id, { audioTrack: track }),
      onParticipantVideoTrack: (id, role, track) => {
        const participant = participants.get(id)
        if (isCall && role === 'camera' && track && !participant?.cameraTrack) {
          toastStore.show({ title: 'Собеседник включил камеру', body: participant?.displayName })
        }
        updateParticipant(id, role === 'camera' ? { cameraTrack: track } : { screenTrack: track })
      },
      onConnectionStateChange: (id, state) => {
        updateParticipant(id, { connectionState: state })
        if (state === 'connected') {
          pendingInitialPeerIds.delete(id)
          checkConnectingDone()
        }
      },
      onCandidateTypeChange: (id, candidateType) => updateParticipant(id, { candidateType }),
      onError: (message) => {
        mesh?.close()
        pipeline?.close()
        setJoinError(message)
        returnHome()
      },
    }
  }

  async function startCall(opts: { name: string; micEnabled: boolean; cameraStream?: MediaStream; limited?: boolean; title?: string }) {
    meshDisplayName = opts.name
    const createOnJoin = consumeRoomCreated(roomCode)
    if (opts.micEnabled) {
      try {
        await acquireMicrophone()
      } catch {
        if (!disposed) toastStore.show({ title: 'Не удалось получить доступ к микрофону' })
      }
    }
    if (disposed) {
      opts.cameraStream?.getTracks().forEach((track) => track.stop())
      return
    }
    selfMuted = !pipeline
    mesh = new MeshCall(roomCode, opts.name, pipeline?.stream ?? new MediaStream(), currentForceRelay, buildHandlers(), createOnJoin,
      opts.limited, roomMeta.invitation, opts.title)

    mesh.setVideoReception(receiveVideo)
    if (opts.cameraStream) {
      cameraPending = true
      try {
        await installCamera(opts.cameraStream, cameraBackground)
      } catch {
        opts.cameraStream.getTracks().forEach(track => track.stop())
        if (!disposed) toastStore.show({ title: 'Не удалось включить камеру' })
      } finally {
        cameraPending = false
      }
    }
  }

  async function acquireMicrophone() {
    const { micId, micGain } = mediaSettings.value
    // Android chooses the input device in the OS; apply the saved choice again
    // here because connecting or dropping a headset resets the route.
    if (isAndroidApp) void androidRequest('audioInputApply')
    const acquired = await createLocalAudioPipeline(micId, conferenceRnnoise ?? rnnoiseAppliesTo('conference'), micGain)
    if (disposed || !mayUseMic) {
      acquired.close()
      return
    }
    try {
      const track = acquired.stream.getAudioTracks()[0]
      if (!track) throw new Error('Microphone returned no audio track')
      monitorSpeaking(acquired.stream)
      mesh?.replaceAudioTrack(track)
      pipeline = acquired
    } catch (err) {
      acquired.close()
      throw err
    }
  }

  function monitorSpeaking(stream: MediaStream) {
    stopSelfSpeaking?.()
    const ctx = getSharedAudioContext()
    const source = ctx.createMediaStreamSource(stream)
    const stop = watchSpeaking(ctx, source, (v) => { selfSpeaking = v })
    stopSelfSpeaking = () => { stop(); source.disconnect() }
  }

  // Switching between P2P and forced-relay requires a fresh RTCPeerConnection
  // per peer (iceTransportPolicy is set at construction and can't change in
  // place) -- so this closes and reopens the whole MeshCall, which the
  // signaling server sees as a normal leave+rejoin. That's the same
  // reconnect path that already gets exercised on every join, just
  // triggered manually instead of on mount.
  function recreateMesh(targetForceRelay: boolean) {
    if (nativeScreenRequested) stopScreenSharing()
    mesh?.close()
    participants.clear()
    currentForceRelay = targetForceRelay
    mesh = new MeshCall(roomCode, meshDisplayName, pipeline?.stream ?? new MediaStream(), currentForceRelay, buildHandlers(), false)
    mesh.setVideoReception(receiveVideo)
    if (cameraOn && cameraStream) {
      const track = cameraStream.getVideoTracks()[0]
      if (track) mesh.setVideoSource('camera', track, cameraStream)
    }
    if (screenSharing && screenStream) {
      const track = screenStream.getVideoTracks()[0]
      if (track) mesh.setVideoSource('screen', track, screenStream)
    }
  }

  function waitForMode(target: 'p2p' | 'relay', timeoutMs: number): Promise<boolean> {
    return new Promise((resolve) => {
      const start = Date.now()
      const iv = window.setInterval(() => {
        if (participants.size === 0 || connectionMode === target) {
          clearInterval(iv)
          resolve(true)
        } else if (Date.now() - start > timeoutMs) {
          clearInterval(iv)
          resolve(false)
        }
      }, 400)
    })
  }

  async function attemptModeSwitch(target: 'p2p' | 'relay') {
    if (switchState === 'switching') return
    const targetForceRelay = target === 'relay'
    if (targetForceRelay === currentForceRelay) {
      modeModalOpen = false
      return
    }
    const previousForceRelay = currentForceRelay
    switchState = 'switching'
    recreateMesh(targetForceRelay)
    const ok = await waitForMode(target, 12000)
    if (ok) {
      switchState = 'success'
      void mediaSettings.update({ forceRelay: targetForceRelay })
      setTimeout(() => {
        modeModalOpen = false
        switchState = 'idle'
      }, 1200)
    } else {
      recreateMesh(previousForceRelay)
      switchFailedRevertedTo = previousForceRelay ? 'relay' : 'p2p'
      switchState = 'failed'
    }
  }

  function closeModeModal() {
    if (switchState === 'switching') return
    modeModalOpen = false
    switchState = 'idle'
  }

  const modeLabel = $derived.by(() => {
    if (conferencePolicy?.limited) return { icon: 'server' as const, text: 'Через сервер' }
    if (connectionMode === 'p2p') return { icon: 'wifi' as const, text: 'P2P' }
    if (connectionMode === 'relay') return { icon: 'server' as const, text: 'Через сервер' }
    if (connectionMode === 'mixed') return { icon: 'server' as const, text: 'Смешанно' }
    return currentForceRelay ? { icon: 'server' as const, text: 'Через сервер' } : { icon: 'wifi' as const, text: 'P2P' }
  })

  onDestroy(() => {
    disposed = true
    clearTimeout(connectingTimeoutId)
    clearTimeout(controlsTimer)
    clearTileHold()
    stopSelfSpeaking?.()
    mesh?.close()
    pipeline?.close()
    releaseCamera()
    if (nativeScreenRequested) stopScreenSharing()
    else screenStream?.getTracks().forEach((t) => t.stop())
    clearRoomMeta(roomCode)
  })

  function setMuted(muted: boolean) {
    selfMuted = muted
    pipeline?.stream.getAudioTracks().forEach((t) => (t.enabled = !muted))
    mesh?.setMicrophoneEnabled(!muted)
  }

  async function toggleMute() {
    if (!mayUseMic || micPending) return
    if (!pipeline) {
      micPending = true
      try {
        await acquireMicrophone()
      } catch {
        if (!disposed) toastStore.show({ title: 'Не удалось получить доступ к микрофону' })
      } finally {
        micPending = false
      }
      if (!pipeline || disposed || !mayUseMic) return
    }
    setMuted(!selfMuted)
  }

  function releaseCamera() {
    const input = cameraInput
    cameraInput = undefined
    cameraStream = undefined
    stopCameraEffect?.()
    stopCameraEffect = undefined
    input?.getTracks().forEach(track => track.stop())
    cameraOn = false
    mesh?.removeVideoSource('camera')
  }

  async function installCamera(input: MediaStream, background: CameraBackground) {
    const track = input.getVideoTracks()[0]
    if (!track) throw new Error('Camera returned no video track')
    let stream = input
    let cleanup: (() => void) | undefined
    if (background.mode !== 'off') {
      const { startCameraBackground } = await import('../lib/media/cameraBackground')
      const effect = await startCameraBackground(input, background, () => {
        if (cameraStream !== stream) return
        releaseCamera()
        toastStore.show({ title: 'Виртуальный фон отключился. Камера остановлена.' })
      })
      stream = effect.stream
      cleanup = effect.stop
    }
    const outgoing = stream.getVideoTracks()[0]
    if (disposed || !mayUseCamera || track.readyState !== 'live' || !outgoing) {
      cleanup?.()
      throw new Error('Camera is unavailable')
    }
    mesh?.setVideoSource('camera', outgoing, stream)
    const old = cameraInput
    stopCameraEffect?.()
    stopCameraEffect = cleanup
    cameraInput = input
    cameraStream = stream
    cameraOn = true
    if (old !== input) {
      old?.getTracks().forEach(item => item.stop())
      track.addEventListener('ended', () => { if (cameraInput === input) releaseCamera() })
    }
    const facing = track.getSettings().facingMode
    if (facing === 'user' || facing === 'environment') cameraFacing = facing
  }

  async function acquireCamera(settings: CameraPreferences, background: CameraBackground,
    options?: Parameters<typeof openConferenceCamera>[1]) {
    const input = await openConferenceCamera(settings, options)
    try {
      await installCamera(input, background)
    } catch (error) {
      input.getTracks().forEach(track => track.stop())
      throw error
    }
  }

  async function toggleCamera() {
    if (cameraPending || !mayUseCamera || videoSuppressed) return
    if (cameraOn) {
      releaseCamera()
      return
    }
    cameraPending = true
    try {
      const permission = await cameraPermission()
      if (disposed) return
      if (permission === 'denied') {
        toastStore.show({ title: 'Нет доступа к камере', body: 'Разрешите камеру в настройках сайта' })
        return
      }
      // getUserMedia opens the browser's permission prompt if needed.
      await acquireCamera(mediaSettings.value, cameraBackground, { facing: mobileCamera ? cameraFacing : undefined })
    } catch {
      const permission = await cameraPermission()
      if (!disposed) toastStore.show({
        title: 'Не удалось включить камеру',
        body: permission === 'denied' ? 'Разрешите камеру в настройках сайта' : undefined,
      })
    } finally {
      cameraPending = false
    }
  }

  async function switchMobileCamera() {
    if (!cameraOn || cameraPending) return
    cameraPending = true
    const previous = cameraFacing
    const facing = previous === 'user' ? 'environment' : 'user'
    const settings = { ...mediaSettings.value, cameraId: undefined }
    try {
      // Devices on mobile often allow only one camera to be open at a time.
      releaseCamera()
      await acquireCamera(settings, cameraBackground, { facing, exactFacing: true })
      cameraFacing = facing
      rememberConferenceFacing(facing)
      if (mediaSettings.value.cameraId) void mediaSettings.update({ cameraId: undefined }).catch(() => {})
    } catch {
      if (!disposed) {
        await acquireCamera(mediaSettings.value, cameraBackground, { facing: previous }).catch(() => {})
        toastStore.show({ title: 'Не удалось переключить камеру' })
      }
    } finally {
      cameraPending = false
    }
  }

  async function applyConferenceMedia(
    next: CameraPreferences & Pick<MediaSettings, 'micId' | 'rnnoiseEnabled' | 'micGain'>,
    background: CameraBackground,
  ) {
    const previous = mediaSettings.value
    const { rnnoiseEnabled: useRnnoise, ...devicePreferences } = next
    const activeInput = cameraInput
    const backgroundChanged = background.mode !== cameraBackground.mode ||
      (background.mode === 'image' && cameraBackground.mode === 'image' && background.image !== cameraBackground.image)
    const deviceChanged = next.cameraId !== previous.cameraId
    const qualityChanged = next.cameraResolution !== previous.cameraResolution || next.cameraFrameRate !== previous.cameraFrameRate
    let nextAudio: LocalAudioPipeline | undefined
    try {
      if (pipeline && next.micId !== previous.micId) {
        nextAudio = await createLocalAudioPipeline(next.micId, useRnnoise, next.micGain, false)
        if (disposed) return
      }
      if (activeInput && deviceChanged) {
        if (mobileCamera) releaseCamera()
        try {
          await acquireCamera(next, background, { facing: mobileCamera ? cameraFacing : undefined, fallback: false })
        } catch (error) {
          if (mobileCamera && !disposed) await acquireCamera(previous, cameraBackground, { facing: cameraFacing }).catch(() => {})
          throw error
        }
        if (mobileCamera) rememberConferenceFacing(cameraFacing)
      } else if (activeInput && (qualityChanged || backgroundChanged)) {
        const track = activeInput.getVideoTracks()[0]
        if (qualityChanged) await track.applyConstraints(cameraLimits(next))
        try {
          if (backgroundChanged || background.mode !== 'off') await installCamera(activeInput, background)
        } catch (error) {
          if (qualityChanged) await track.applyConstraints(cameraLimits(previous)).catch(() => {})
          throw error
        }
      }
      if (disposed) return
      if (nextAudio) {
        const track = nextAudio.stream.getAudioTracks()[0]
        track.enabled = !selfMuted
        mesh?.replaceAudioTrack(track)
        const old = pipeline
        pipeline = nextAudio
        nextAudio = undefined
        monitorSpeaking(pipeline.stream)
        old?.close()
      } else {
        pipeline?.setRnnoiseEnabled(useRnnoise)
        pipeline?.setGain(next.micGain)
      }
      cameraBackground = background
      saveCameraBackground(authStore.user?.username ?? '', background)
      conferenceRnnoise = useRnnoise
      await mediaSettings.update(devicePreferences)
    } finally {
      nextAudio?.close()
    }
  }

  onMount(() => {
    if (isAndroidApp && !isCall) void androidRequest<boolean>('screenStreamSupported', {}, 1000).then(supported => {
      if (!disposed) nativeScreenAvailable = supported === true
    })
    // The server's egress budget decides whether a broadcast can be recorded
    // server-side; read it once so the quality picker can warn honestly.
    if (!isCall) {
      void fetch('/api/conferences/' + encodeURIComponent(roomCode) + '/broadcast', { cache: 'no-store' })
        .then(response => response.ok ? response.json() : undefined)
        .then(body => { if (!disposed && body && typeof body.egressMbps === 'number') serverEgressMbps = body.egressMbps })
        .catch(() => {})
    }
  })

  async function pollNativeScreen() {
    const state = await androidRequest<{ active: boolean; pending: boolean; error: string }>(
      'screenStreamState', { room: roomCode, mode: 'share' }, 1000)
    if (disposed || !nativeScreenRequested) return
    if (state && typeof state === 'object') {
      screenSharing = state.active
      screenPending = state.pending
      if (!state.active && !state.pending) {
        nativeScreenRequested = false
        if (state.error) toastStore.show({ title: state.error })
        return
      }
    }
    screenPoll = setTimeout(() => void pollNativeScreen(), 650)
  }

  function stopScreenSharing() {
    if (nativeScreenRequested) {
      nativeScreenRequested = false
      clearTimeout(screenPoll)
      void androidRequest('screenStreamStop', { room: roomCode, mode: 'share' })
    }
    screenPending = false
    screenStream?.getTracks().forEach((track) => track.stop())
    screenStream = undefined
    screenSharing = false
    mesh?.removeVideoSource('screen')
  }

  async function toggleScreenShare() {
    if (screenSharing) {
      stopScreenSharing()
      return
    }
    if (!mayShareScreen || videoSuppressed || screenPending) return
    // Ask for quality first: the ceiling comes from the conference policy and
    // the measurement is a hint, so the choice belongs to the user. Android
    // goes through the same dialog -- the picked profile is handed to the
    // native capture service, which used to be hardcoded to 720p15.
    screenQualityOpen = true
  }

  /** Actually starts the share with the option picked in the modal. */
  async function startScreenShare(option: QualityOption) {
    screenQualityOpen = false
    if (!mayShareScreen || videoSuppressed || screenPending) return
    if (isAndroidApp) {
      if (!nativeScreenAvailable || !localParticipantId) return
      nativeScreenRequested = true
      screenPending = true
      await androidRequest('screenStreamStart', {
        room: roomCode, mode: 'share', participant: localParticipantId,
        quality: `${option.height}p${option.fps}`,
      }, 120_000)
      await pollNativeScreen()
      return
    }
    screenPending = true
    try {
      const profile = {
        width: Math.round(option.height * 16 / 9),
        height: option.height,
        fps: option.fps,
        bitrate: option.bitrate,
      }
      const stream = await captureScreen(profile, false)
      if (disposed || !mayShareScreen || videoSuppressed) {
        stream.getTracks().forEach(track => track.stop())
        return
      }
      screenStream = stream
      const track = stream.getVideoTracks()[0]
      track.addEventListener('ended', () => {
        if (screenStream === stream) void toggleScreenShare()
      })
      mesh?.setVideoSource('screen', track, stream)
      screenSharing = true
    } catch (error) {
      if (!(error instanceof DOMException && (error.name === 'NotAllowedError' || error.name === 'AbortError'))) {
        toastStore.show({ title: 'Не удалось начать демонстрацию экрана' })
      }
    } finally {
      screenPending = false
    }
  }

  async function leave() {
    if (recorder && !await recorder.finish()) return
    if (callId) directCallStore.hangUp(callId)
    returnHome()
  }

  let linkCopied = $state(false)

  async function copyLink() {
    await navigator.clipboard.writeText(location.href)
    linkCopied = true
    setTimeout(() => {
      linkCopied = false
    }, 2000)
  }

  let moreMenuOpen = $state(false)
  let moreMenuRoot: HTMLDivElement | undefined = $state()

  // Conference reactions. An emoji is a one-off that floats over the sender's
  // tile for a moment; a raised hand is a state that stays up until lowered or
  // the participant leaves, so it lives in its own map keyed by participant id.
  let reactionsOpen = $state(false)
  let reactionMenuRoot: HTMLDivElement | undefined = $state()
  let emojiPickerOpen = $state(false)
  let raisedHand = $state(false)
  let raisedHands = $state<Record<string, boolean>>({})
  let reactions = $state<{ key: number; id: string; emoji: string }[]>([])
  let reactionSeq = 0
  const REACTION_LIFETIME_MS = 3200

  function showReaction(id: string, emoji: string) {
    const key = ++reactionSeq
    reactions = [...reactions, { key, id, emoji }]
    setTimeout(() => {
      reactions = reactions.filter((item) => item.key !== key)
    }, REACTION_LIFETIME_MS)
  }

  function sendReaction(emoji: string) {
    reactionsOpen = false
    emojiPickerOpen = false
    recentEmoji.push(emoji)
    // The sender sees its own reaction immediately; the server relays it to
    // everyone else only.
    if (localParticipantId) showReaction(localParticipantId, emoji)
    mesh?.sendReaction(emoji)
  }

  function toggleHand() {
    raisedHand = !raisedHand
    reactionsOpen = false
    if (localParticipantId) raisedHands = { ...raisedHands, [localParticipantId]: raisedHand }
    mesh?.setHand(raisedHand)
  }

  function onWindowClick(e: MouseEvent) {
    if (moreMenuRoot && !moreMenuRoot.contains(e.target as Node)) moreMenuOpen = false
    if (reactionMenuRoot && !reactionMenuRoot.contains(e.target as Node)) reactionsOpen = false
  }

  function onCopyLinkClick() {
    void copyLink()
    setTimeout(() => (moreMenuOpen = false), 600)
  }

  function onWindowKeydown(e: KeyboardEvent) {
    if (e.key !== 'Escape' || mediaSettingsOpen || shareOpen) return
    if (participantMenu) participantMenu = undefined
    else if (chatPanelOpen) chatPanelOpen = false
    else if (fullscreenOn) setFullscreen(false)
    else if (modeModalOpen) closeModeModal()
  }

  async function unblockAudio() {
    const els = [...document.querySelectorAll('audio')]
    const results = await Promise.allSettled(els.map((el) => el.play()))
    audioUnblock.blocked = results.some((r) => r.status === 'rejected')
  }
</script>

<svelte:window onclick={onWindowClick} onkeydown={onWindowKeydown}
  onpointerdown={onCallPointerDown} onpointermove={onCallPointerMove}
  onpointerup={onCallPointerUp} onpointercancel={onCallPointerUp} />

{#if !preJoinDone}<AppHeader />{/if}

{#if !preJoinDone && isCall}
  <div class="call-starting">
    <p role="status">Подключаем звонок…</p>
    <button class="danger" type="button" onclick={leave}>Завершить звонок</button>
  </div>
{:else if !preJoinDone}
  <PreJoinModal
    username={authStore.user!.username}
    initialDisplayName={authStore.user!.displayName}
    avatar={authStore.user?.avatar}
    initialMicEnabled={mediaSettings.value.micEnabledDefault}
    {joining}
    creating={isRoomCreated(roomCode)}
    onConfirm={(opts) => {
      joining = true
      void mediaSettings.update({ micEnabledDefault: opts.micEnabled })
      void startCall(opts)
    }}
    onCancel={() => returnHome()}
  />
{/if}

{#if preJoinDone}
<div class="call-workspace">
<div class="call">
  <header class="call-header">
    <div class="header-left">
      <AppMenuButton />
      <div class="call-heading">
        <h1 title={conferenceTitle}>{isCall ? 'Звонок' : conferenceTitle || 'Конференция'}</h1>
        {#if !isCall}<span class="call-code">{roomCode}</span>{/if}
      </div>
      {#if !connecting}
        <button
          class="badge mode-badge {connectionMode === 'p2p' ? 'success' : ''}"
          onclick={() => (modeModalOpen = true)}
          aria-label="Способ соединения"
          title={modeLabel.text}
        >
          <Icon name={modeLabel.icon} size={14} />
          <span class="mode-label">{modeLabel.text}</span>
        </button>
      {/if}
    </div>
    <div class="header-center">
      {#if !isCall && !connecting}
        <div class="conference-tools">
          <ConferenceBroadcast bind:this={broadcast} {roomCode} capture={capturing}
            bind:streams={broadcasts} bind:players bind:sources={broadcastSources}
            {receiveVideo} onReceiveVideo={setVideoReception} />
          <ConferenceRecorder bind:this={recorder} bind:capturing room={roomCode} sources={recordingSources}
            allowLocal={conferencePolicy?.localRecordingAllowed ?? false} title={conferenceTitle} />
        </div>
      {/if}
      <div class="call-layout-actions">
      {#if !isCall}
        <button type="button" class="icon-btn ghost" onclick={() => shareOpen = true}
          aria-label="Пригласить в конференцию" title="Пригласить в конференцию"><Icon name="link" size={17} /></button>
        <button
          class="icon-btn ghost {autoMode ? 'primary' : ''}"
          onclick={() => (autoMode = !autoMode)}
          title="Авто: главным становится говорящий или тот, кто демонстрирует экран"
          aria-label="Автовыбор главного участника"
        >
          <Icon name="zap" size={16} />
        </button>
        <button
          class="icon-btn ghost {layoutMode === 'grid' ? 'primary' : ''}"
          onclick={() => (layoutMode = 'grid')}
          title="Сетка"
          aria-label="Режим сетки"
        >
          <Icon name="grid" size={16} />
        </button>
        <button
          class="icon-btn ghost {layoutMode === 'sidebar' ? 'primary' : ''}"
          onclick={() => (layoutMode = 'sidebar')}
          title="Один крупный + остальные сбоку"
          aria-label="Режим спикера"
        >
          <Icon name="columns" size={16} />
        </button>
      {/if}
      {#if !isCall}
      <button
        class="icon-btn ghost chat-toggle {chatPanelOpen ? 'primary' : ''}"
        onclick={() => (chatPanelOpen = !chatPanelOpen)}
        title="Чат конференции"
        aria-label="Чат конференции"
        aria-expanded={chatPanelOpen}
        aria-controls="conference-messenger"
      >
        <Icon name="chat" size={16} />
        {#if !chatPanelOpen && conferenceChatUnread > 0}<span class="badge success chat-toggle-badge">{conferenceChatUnread}</span>{/if}
      </button>
      {/if}
      </div>
    </div>
    <div class="header-profile"><AppHeader compact /></div>
  </header>

  {#if players.length}
    <section class="broadcast-players" aria-label="Трансляции конференции">
      {#each players as player (player.username)}
        <ConferenceBroadcastPlayer {player} name={participantNames[player.username] || player.username}
          onPause={() => broadcast?.toggle(player.username)} />
      {/each}
    </section>
  {/if}
  {#if videoSuppressed}<p class="broadcast-suppressed hint" role="status">Передача вашей камеры и экрана приостановлена на время трансляции</p>{/if}

  {#if audioUnblock.blocked}
    <button class="danger audio-unblock" onclick={unblockAudio}><Icon name="volume" size={16} /> Включить звук</button>
  {/if}

  {#if connecting}
    <div class="connecting">
      <div class="spinner"></div>
      <p class="hint">Подключение…</p>
    </div>
  {/if}

  {#snippet broadcastToggle(username: string)}
    {#if broadcasts.length > 1 && broadcasts.some(stream => stream.username === username)}
      {@const playing = players.some(player => player.username === username)}
      <button class="icon-btn ghost broadcast-toggle" type="button"
        aria-label={`${playing ? 'Приостановить трансляцию' : 'Смотреть трансляцию'}: ${participantNames[username] || username}`}
        aria-pressed={playing} title={playing ? 'Приостановить трансляцию' : 'Смотреть трансляцию'}
        onclick={(event) => { event.stopPropagation(); broadcast?.toggle(username) }}>
        <Icon name={playing ? 'pause' : 'play'} size={14} />
      </button>
    {/if}
  {/snippet}

  {#snippet selfTileInner()}
    {#if screenSharing && isAndroidApp}
      <div class="avatar-wrap"><Icon name="screen-share" size={38} /></div>
    {:else if screenSharing}
      <!-- svelte-ignore a11y_media_has_caption -->
      <video bind:this={localScreenEl} autoplay playsinline muted class="primary"></video>
    {:else if cameraOn}
      <!-- svelte-ignore a11y_media_has_caption -->
      <video bind:this={localCameraEl} autoplay playsinline muted class="primary"></video>
    {:else}
      <div class="avatar-wrap">
        <Avatar
          username={authStore.user?.username ?? ''}
          displayName={authStore.user?.displayName ?? ''}
          src={authStore.user?.avatar || undefined}
        />
      </div>
    {/if}
    {#if screenSharing && cameraOn}
      <!-- svelte-ignore a11y_media_has_caption -->
      <video bind:this={localCameraEl} autoplay playsinline muted class="pip"></video>
    {/if}
    <div class="meta">
      <span class="name">Вы</span>
      {@render broadcastToggle(authStore.user?.username ?? '')}
      {#if selfMuted}
        <span class="muted-badge" aria-label="Микрофон выключен" title="Микрофон выключен">
          <Icon name="mic-off" size={14} />
        </span>
      {/if}
    </div>
  {/snippet}

  {#snippet tileOverlays(participantId: string)}
    {#if participantId && raisedHands[participantId]}
      <span class="hand-badge" role="img" aria-label="Рука поднята" title="Рука поднята">✋</span>
    {/if}
    {#each reactions.filter((item) => item.id === participantId) as item (item.key)}
      <span class="reaction-float" aria-hidden="true">{item.emoji}</span>
    {/each}
  {/snippet}

  {#snippet tile(id: string, size: 'normal' | 'large', audioEnabled: boolean)}
    {#if id === 'self'}
      <!-- svelte-ignore a11y_click_events_have_key_events -->
      <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
      <div
        class="tile self {size}"
        class:speaking={selfSpeaking}
        class:draggable-tile={!autoMode}
        draggable={!autoMode}
        role="group"
        ondragstart={(e) => onTileDragStart('self', e)}
        ondragover={(e) => e.preventDefault()}
        ondrop={() => onTileDrop('self')}
        onclick={() => selectMain('self', size)}
      >
        {@render selfTileInner()}
        {@render tileOverlays(localParticipantId ?? '')}
      </div>
    {:else}
      {@const p = participants.get(id)}
      {#if p}
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div
          class="tile-wrap {size}"
          class:draggable-tile={!autoMode}
          draggable={!autoMode}
          ondragstart={(e) => onTileDragStart(id, e)}
          ondragover={(e) => e.preventDefault()}
          ondrop={() => onTileDrop(id)}
          onclick={() => selectMain(id, size)}
          oncontextmenu={(event) => onTileContext(event, id)}
          onpointerdown={(event) => onTileHold(event, id)}
        >
          <ParticipantTile
            username={p.username}
            displayName={p.displayName}
            avatar={p.avatar}
            audioTrack={p.audioTrack}
            cameraTrack={p.cameraTrack}
            screenTrack={p.screenTrack}
            connectionState={p.connectionState}
            onSpeakingChange={(v) => updateParticipant(id, { speaking: v })}
            {audioEnabled}
            titleAction={broadcastToggle}
          />
          {@render tileOverlays(id)}
          <button type="button" class="icon-btn ghost participant-actions" aria-label={`Действия: ${p.displayName}`}
            onclick={(event) => {
              event.stopPropagation()
              const rect = event.currentTarget.getBoundingClientRect()
              openParticipantMenu(id, rect.right - 250, rect.bottom + 4)
            }}><Icon name="more" size={17} /></button>
        </div>
      {/if}
    {/if}
  {/snippet}

  {#if layoutMode === 'grid' && !fullscreenOn}
    <div class="grid" class:hidden={connecting} class:single={orderedTiles.rest.length === 0}
      style:--participant-count={orderedTiles.all.length}>
      {@render tile(orderedTiles.main, 'normal', true)}
      {#each orderedTiles.rest as id (id)}
        {@render tile(id, 'normal', true)}
      {/each}
    </div>
  {:else}
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div
      class="sidebar-layout"
      class:hidden={connecting}
      class:fullscreen={fullscreenOn}
      onmousemove={fullscreenOn ? onFullscreenPointerMove : undefined}
      onmouseleave={fullscreenOn ? onFullscreenPointerLeave : undefined}
    >
      <div class="main-pane">
        {@render tile(orderedTiles.main, 'large', true)}
        <button
          class="icon-btn ghost expand-btn"
          class:revealed={cursorNearButton || touchChromeVisible}
          onclick={() => setFullscreen(!fullscreenOn)}
          aria-label={fullscreenOn ? 'Свернуть' : 'На весь экран'}
        >
          <Icon name={fullscreenOn ? 'minimize' : 'maximize'} size={16} />
        </button>
      </div>
      <div class="side-strip" class:revealed={cursorNearLeft}>
        {#each orderedTiles.all as id (id)}
          {@render tile(id, 'normal', id !== orderedTiles.main)}
        {/each}
      </div>
    </div>
  {/if}

  {#if fullscreenOn}
    <div class="fullscreen-app-menu" class:revealed={touchChromeVisible}><AppMenuButton /></div>
  {/if}
  {#if fullscreenOn && !controlsVisible}
    <button type="button" class="icon-btn ghost reveal-controls" aria-label="Показать управление"
      onpointerup={(event) => { if (event.pointerType === 'touch') showControls() }} onclick={showControls}>
      <Icon name="chevron-down" size={18} />
    </button>
  {/if}
  <div class="controls" role="group" aria-label="Управление звонком" class:fullscreen-controls={fullscreenOn} class:controls-hidden={fullscreenOn && !controlsVisible}
    inert={fullscreenOn && !controlsVisible} onfocusin={showControls}>
    {#if !connecting}
      <button
        class="icon-btn {cameraOn ? 'primary' : ''}"
        onclick={toggleCamera}
        disabled={cameraPending || !mayUseCamera || videoSuppressed}
        aria-label={cameraOn ? 'Выключить камеру' : 'Включить камеру'}
      >
        <Icon name={cameraOn ? 'camera' : 'camera-off'} />
      </button>
      {#if mobileCamera && cameraOn && !isCall}
        <button class="icon-btn" type="button" disabled={cameraPending} onclick={switchMobileCamera}
          aria-label={cameraFacing === 'user' ? 'Переключить на заднюю камеру' : 'Переключить на переднюю камеру'}>
          <Icon name="camera-switch" />
        </button>
      {/if}
      <button
        class="icon-btn {screenSharing ? 'primary' : ''}"
        onclick={toggleScreenShare}
        disabled={!mayShareScreen || videoSuppressed || screenPending || (isAndroidApp && !nativeScreenAvailable)}
        title={isAndroidApp && !nativeScreenAvailable ? (isCall ? 'Захват экрана доступен в конференциях' : 'Обновите приложение для захвата экрана') : undefined}
        aria-label={screenSharing ? 'Остановить демонстрацию' : 'Демонстрация экрана'}
      >
        <Icon name="screen-share" />
      </button>
      <button
        class="icon-btn call-mic {selfMuted ? 'danger' : ''}"
        onclick={toggleMute}
        disabled={!mayUseMic || micPending}
        aria-label={selfMuted ? 'Включить микрофон' : 'Выключить микрофон'}
      >
        <Icon name={selfMuted ? 'mic-off' : 'mic'} />
      </button>
      {#if !isCall}
        <div class="dropdown reaction-menu" bind:this={reactionMenuRoot}>
          <button class="icon-btn" class:primary={raisedHand}
            onclick={() => (reactionsOpen = !reactionsOpen)}
            aria-label="Реакции" title="Реакции" aria-expanded={reactionsOpen} aria-haspopup="dialog">
            <Icon name="smile" />
          </button>
          {#if reactionsOpen}
            <div class="dropdown-menu up reaction-picker" role="dialog" aria-label="Реакции">
              <button type="button" class="reaction reaction-hand" class:active={raisedHand}
                onclick={toggleHand} aria-pressed={raisedHand}
                title={raisedHand ? 'Опустить руку' : 'Поднять руку'} aria-label={raisedHand ? 'Опустить руку' : 'Поднять руку'}>✋</button>
              {#each recentEmoji.items.slice(0, 6) as emoji (emoji)}
                <button type="button" class="reaction" onclick={() => sendReaction(emoji)} aria-label={`Реакция ${emoji}`}>{emoji}</button>
              {/each}
              <button type="button" class="reaction reaction-more" onclick={() => { reactionsOpen = false; emojiPickerOpen = true }}
                aria-label="Все эмодзи" title="Все эмодзи">…</button>
            </div>
          {/if}
        </div>
      {/if}
      <div class="dropdown more-menu" bind:this={moreMenuRoot}>
        <button class="icon-btn" onclick={() => (moreMenuOpen = !moreMenuOpen)} aria-label="Ещё">
          <Icon name="more" />
        </button>
        {#if moreMenuOpen}
          <div class="dropdown-menu up">
            <button class:copied={linkCopied} onclick={onCopyLinkClick}>
              <Icon name="link" size={16} />
              {linkCopied ? 'Ссылка скопирована' : 'Скопировать ссылку'}
            </button>
            {#if !isCall}
              <button type="button" onclick={() => { moreMenuOpen = false; mediaSettingsOpen = true }}>
                <Icon name="settings" size={16} /> Настройки
              </button>
              {#if conferencePolicy && (conferencePolicy.canManage || !conferencePolicy.limited)}
                <button type="button" onclick={() => { moreMenuOpen = false; permissionsOpen = true }}>
                  <Icon name="users" size={16} /> Управление конференцией
                </button>
              {/if}
            {/if}
          </div>
        {/if}
      </div>
    {/if}
    {#if fullscreenOn}
      <button class="icon-btn ghost fullscreen-exit" type="button" aria-label="Выйти из полноэкранного режима" onclick={() => setFullscreen(false)}>
        <Icon name="minimize" />
      </button>
    {/if}
    <button class="icon-btn danger leave-call" onclick={leave} aria-label="Выйти">
      <Icon name="phone" />
    </button>
  </div>
</div>
{#if chatPanelOpen}
  <aside class="conference-messenger" id="conference-messenger" aria-label="Чат конференции">
    <div class="conference-messenger-toolbar">
      <div class="mobile-conference-logo"><AppMenuButton /></div>
      <span>Чаты</span>
      <button type="button" class="icon-btn ghost" aria-label="К конференции" title="К конференции" onclick={() => (chatPanelOpen = false)}>
        <Icon name="x" size={19} />
      </button>
    </div>
    <div class="conference-messenger-body">
      <ChatView activeConference={roomCode} activeConferenceCanWrite={mayWriteChat} />
    </div>
  </aside>
{/if}
</div>
{/if}

{#if permissionsOpen && conferencePolicy && (conferencePolicy.canManage || !conferencePolicy.limited)}
  <ConferencePermissions policy={conferencePolicy} names={participantNames} save={savePermissions}
    rename={renameConference} setParticipant={setParticipantRights} onClose={() => (permissionsOpen = false)} />
{/if}

{#if mediaSettingsOpen}
  <ConferenceMediaSettings initialBackground={cameraBackground} liveCamera={cameraStream}
    rnnoiseEnabled={conferenceRnnoise ?? rnnoiseAppliesTo('conference')}
    onApply={applyConferenceMedia} onClose={() => (mediaSettingsOpen = false)} />
{/if}

{#if participantMenu && menuPeer}
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="participant-menu-dismiss" onpointerdown={() => (participantMenu = undefined)}></div>
  <div class="participant-menu stack" role="dialog" aria-label={menuPeer.displayName}
    style:left={participantMenu.x + 'px'} style:top={participantMenu.y + 'px'}>
    {#if !isCall}
      <button type="button" class="ghost" onclick={() => pinParticipant(menuPeer!.id)}>
        <Icon name="bookmark" size={16} />
        {!autoMode && manualMainId === menuPeer.id && layoutMode === 'sidebar' ? 'Открепить участника' : 'Закрепить участника'}
      </button>
    {/if}
    {#if layoutMode === 'sidebar' && conferencePolicy?.canManage && conferencePolicy.members?.[menuPeer.username]}
      <div class="participant-permissions row">
        {#each (['microphone', 'camera', 'screen'] as const) as source}
          {@const allowed = (conferencePolicy.members[menuPeer.username].rights & conferenceRight[source]) !== 0}
          {@const label = conferencePermissions.find(p => p.right === conferenceRight[source])!.label}
          <button type="button" class="icon-btn" class:danger={!allowed} aria-label={label}
            aria-pressed={allowed} title={label}
            onclick={() => toggleParticipantRight(menuPeer!.username, conferenceRight[source])}>
            <Icon name={source === 'microphone' ? (allowed ? 'mic' : 'mic-off') :
              source === 'camera' ? (allowed ? 'camera' : 'camera-off') : 'screen-share'} size={17} />
          </button>
        {/each}
      </div>
    {/if}
    <label>
      Громкость участника
      <input type="range" min="0" max="2" step="0.05" value={mediaSettings.volumeFor(menuPeer.username)}
        style:--fill={`${mediaSettings.volumeFor(menuPeer.username) * 50}%`}
        oninput={(event) => { if (menuPeer) mediaSettings.setPeerVolume(menuPeer.username, event.currentTarget.valueAsNumber) }} />
    </label>
  </div>
{/if}

{#if emojiPickerOpen}
  <div class="modal-overlay" role="presentation"
    onclick={(event) => { if (event.target === event.currentTarget) emojiPickerOpen = false }}>
    <div class="modal reaction-emoji-modal" role="dialog" aria-label="Выбор эмодзи">
      <EmojiPicker onPick={(emoji) => sendReaction(emoji)} onClose={() => (emojiPickerOpen = false)} />
    </div>
  </div>
{/if}

{#if screenQualityOpen && conferencePolicy}
  <ScreenQualityModal policy={conferencePolicy}
    measure={() => mesh?.availableBroadcastBitrate() ?? 0}
    serverBudgetMbps={serverEgressMbps}
    onStart={startScreenShare}
    onClose={() => (screenQualityOpen = false)} />
{/if}

{#if shareOpen}
  <ConferenceShare {roomCode} onClose={() => shareOpen = false} />
{/if}

{#if modeModalOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="modal-overlay"
    onclick={(e) => {
      if (e.target === e.currentTarget) closeModeModal()
    }}
  >
    <div class="modal mode-modal">
      <h3>Способ соединения</h3>
      <div class="mode-options">
        <button
          class="mode-option {!currentForceRelay ? 'active' : ''}"
          title="Прямое соединение между участниками — быстрее, но не всегда устанавливается."
          disabled={switchState === 'switching'}
          onclick={() => attemptModeSwitch('p2p')}
        >
          <Icon name="wifi" size={26} />
          <span>P2P</span>
        </button>
        <button
          class="mode-option {currentForceRelay ? 'active' : ''}"
          title="Трафик всегда идёт через сервер — медленнее, но надёжнее."
          disabled={switchState === 'switching'}
          onclick={() => attemptModeSwitch('relay')}
        >
          <Icon name="server" size={26} />
          <span>Через сервер</span>
        </button>
      </div>
      {#if switchState === 'switching'}
        <div class="switch-status">
          <div class="spinner small"></div>
          <span>Переключение…</span>
        </div>
      {:else if switchState === 'success'}
        <div class="switch-status success">
          <Icon name="check" size={18} />
          <span>Готово</span>
        </div>
      {:else if switchState === 'failed'}
        <div class="switch-status failed">
          <Icon name="x" size={18} />
          <span>
            Не удалось переключить, вернулись к {switchFailedRevertedTo === 'p2p' ? 'P2P' : 'через сервер'}
          </span>
          <button class="icon-btn ghost" onclick={closeModeModal} aria-label="Закрыть">
            <Icon name="x" size={16} />
          </button>
        </div>
      {/if}
    </div>
  </div>
{/if}

<style>
  .call-starting { display: grid; place-content: center; justify-items: center; height: 100%; gap: 0.75rem; }

  .call-workspace {
    display: flex;
    position: relative;
    flex: 1;
    min-height: 0;
    overflow: hidden;
  }
  .conference-messenger {
    display: flex;
    flex: 0 0 clamp(21rem, 32vw, 30rem);
    min-width: 0;
    flex-direction: column;
    background: var(--bg);
    border-left: 1px solid var(--border);
  }
  .mobile-conference-logo { display: none; }
  @media (max-width: 860px) {
    .conference-messenger {
      position: absolute;
      inset: 0;
      z-index: 55;
      border-left: 0;
    }
    .mobile-conference-logo { display: flex; }
  }
  .fullscreen-app-menu {
    position: fixed;
    inset: max(0.35rem, env(safe-area-inset-top)) auto auto 0.6rem;
    z-index: 49;
    opacity: 0;
    border-radius: var(--radius-md);
    background: var(--surface);
    transition: opacity 160ms ease;
  }
  .fullscreen-app-menu :global(button) { pointer-events: none; }
  .fullscreen-app-menu:is(.revealed, :focus-within) { opacity: 1; }
  .fullscreen-app-menu:is(.revealed, :focus-within) :global(button) { pointer-events: auto; }
  @media (any-hover: hover) {
    .fullscreen-app-menu:hover { opacity: 1; }
    .fullscreen-app-menu:hover :global(button) { pointer-events: auto; }
  }
  @media (hover: none) {
    .fullscreen-app-menu:not(.revealed) { pointer-events: none; }
    .fullscreen-controls .fullscreen-exit { display: none; }
  }
  .conference-messenger-toolbar {
    display: flex;
    align-items: center;
    gap: 0.45rem;
    min-height: 3.35rem;
    padding: 0.25rem 0.65rem;
    border-bottom: 1px solid var(--border);
    background: var(--surface);
    font-weight: 600;
  }
  .conference-messenger-toolbar > button { margin-left: auto; border-color: transparent; }
  .conference-messenger-body { flex: 1; min-height: 0; }

  .call {
    display: flex;
    flex: 1;
    min-width: 0;
    flex-direction: column;
    gap: 0.75rem;
    padding: 0 0 0.75rem;
    overflow: hidden;
  }
  .broadcast-toggle { width: 2rem; height: 2rem; flex: none; padding: 0; }
  .broadcast-players {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 170px), 1fr));
    gap: 0.35rem;
    overflow: auto;
    max-height: 38dvh;
    flex: 0 0 auto;
    padding-inline: 0.6rem;
  }
  .broadcast-suppressed { margin: 0; text-align: center; }
  .audio-unblock { align-self: center; }
  .call-header {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
    grid-template-areas: "identity actions profile";
    gap: 0.35rem 0.65rem;
    align-items: center;
    padding: 0.35rem max(0.6rem, env(safe-area-inset-right)) 0.35rem max(0.6rem, env(safe-area-inset-left));
    border-bottom: 1px solid var(--border);
  }
  .header-left, .header-center, .call-layout-actions, .conference-tools {
    display: flex;
    align-items: center;
    min-width: 0;
    gap: 0.4rem;
  }
  .header-left { grid-area: identity; }
  .header-center { grid-area: actions; justify-content: center; }
  .header-profile { grid-area: profile; justify-self: end; }
  .call-layout-actions { gap: 0.2rem; }
  .conference-tools + .call-layout-actions { margin-inline-start: 0.65rem; }
  .call-heading { display: flex; align-items: baseline; gap: 0.35rem; min-width: 0; }
  .call-heading h1 { font-size: 1rem; margin: 0; max-width: 32vw; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .conference-tools { flex-wrap: wrap; }
  .conference-tools:empty { display: none; }
  .conference-tools :global(.conference-tool-button) {
    padding: 0.38rem 0.58rem;
    min-height: 2.2rem;
    border-radius: var(--radius-md);
    border-color: transparent;
    background: var(--surface-2);
    font-size: 0.8rem;
    white-space: nowrap;
  }
  .conference-tools :global(.conference-tool-button:hover) { border-color: var(--accent); }
  .conference-tools :global(.record-action-dot) {
    width: 0.55rem;
    height: 0.55rem;
    border-radius: 50%;
    background: var(--danger);
    flex: none;
  }
  .call:has(.sidebar-layout.fullscreen) :global(.archive-indicator) {
    position: fixed;
    z-index: 46;
    top: 0.7rem;
    left: 50%;
    transform: translateX(-50%);
    pointer-events: none;
  }
  .call-code { flex: none; white-space: nowrap; font-size: 0.72rem; color: var(--text-dim); }
  .leave-call :global(svg) { transform: rotate(135deg); }
  @media (max-width: 900px) {
    .call-header {
      grid-template-columns: minmax(0, 1fr) auto;
      grid-template-areas: "identity profile" "actions actions";
    }
    .header-center:has(.call-layout-actions:empty):not(:has(.conference-tools)) { display: none; }
    .call-heading h1 { max-width: 46vw; }
    .mode-badge { flex: none; }
    .mode-label { display: none; }
  }
  @media (max-width: 520px), (pointer: coarse) and (orientation: landscape) {
    .call { gap: 0.4rem; padding-bottom: max(0.4rem, env(safe-area-inset-bottom)); }
    .header-center { flex-wrap: wrap; }
    .conference-tools :global(.conference-tool-button) { min-height: 44px; }
    .call-layout-actions .icon-btn { width: 44px; height: 44px; }
  }
  @media (orientation: landscape) and (max-height: 480px) and (min-width: 690px) {
    .call-header {
      grid-template-columns: minmax(12rem, 1fr) minmax(0, max-content) auto;
      grid-template-areas: "identity actions profile";
    }
    .call-header .conference-tools :global(.broadcast-icon-button) { width: 44px; justify-content: center; }
    .call-header .conference-tools :global(.broadcast-icon-button span) { display: none; }
    .broadcast-players { max-height: 33dvh; }
    .call:has(.broadcast-players) .grid :global(.tile) { gap: 0.25rem; padding: 0.35rem; }
    .call:has(.broadcast-players) .grid :global(.tile > :is(.avatar-wrap, video.primary)) { max-height: 12dvh; }
    .call:has(.broadcast-players) .grid :global(.avatar-wrap .avatar-circle) { font-size: 2.25rem; }
    .header-center { flex-wrap: wrap; }
    .call { gap: 0.3rem; }
    .controls { padding-block: 0.25rem; }
  }
  .chat-toggle {
    position: relative;
  }
  .chat-toggle-badge {
    position: absolute;
    top: -0.25rem;
    right: -0.25rem;
    min-width: 1.2rem;
    height: 1.2rem;
    padding: 0 0.3rem;
    font-size: 0.65rem;
    justify-content: center;
  }
  .connecting {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 1rem;
  }
  .spinner {
    width: 2.5rem;
    height: 2.5rem;
    border-radius: 50%;
    border: 3px solid var(--border);
    border-top-color: var(--accent);
    animation: spin 0.8s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  .grid, .sidebar-layout:not(.fullscreen) { margin-inline: clamp(0.4rem, 1vw, 0.8rem); }
  .grid {
    --max-tile-columns: 4;
    display: grid;
    grid-template-columns: repeat(min(var(--participant-count), var(--max-tile-columns)), minmax(0, min(100%, 32rem)));
    grid-auto-rows: min-content;
    align-items: start;
    align-content: safe center;
    justify-content: safe center;
    gap: 0.75rem;
    flex: 1;
    min-height: 0;
    overflow-y: auto;
  }
  .grid.single {
    grid-template-columns: minmax(0, min(100%, 34rem));
    justify-content: center;
    align-content: center;
  }
  .grid.hidden { display: none; }
  .tile-wrap { position: relative; min-width: 0; }
  .participant-actions {
    position: absolute;
    top: 0.85rem;
    right: 0.85rem;
    width: 2rem;
    height: 2rem;
    background: color-mix(in srgb, var(--bg) 78%, transparent);
  }
  .main-pane .participant-actions { right: 3.5rem; }
  .participant-menu-dismiss { position: fixed; inset: 0; z-index: 52; }
  .participant-menu {
    position: fixed;
    z-index: 53;
    width: min(250px, calc(100vw - 16px));
    padding: 0.6rem;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-md);
  }
  .participant-menu button { display: flex; align-items: center; gap: 0.4rem; }
  .participant-permissions { justify-content: flex-start; gap: 0.4rem; }
  .participant-menu label { display: grid; gap: 0.3rem; padding: 0.25rem; font-size: 0.85rem; }
  .participant-menu input { width: 100%; }
  @media (max-width: 640px) and (orientation: portrait) {
    .grid { grid-template-columns: minmax(0, 1fr); }
  }
  @media (max-width: 760px) {
    .grid { --max-tile-columns: 2; }
  }
  .draggable-tile {
    cursor: grab;
  }
  .draggable-tile:active {
    cursor: grabbing;
  }
  .sidebar-layout {
    display: flex;
    flex: 1;
    min-height: 0;
    gap: 0.75rem;
    position: relative;
  }
  .sidebar-layout.hidden {
    display: none;
  }
  .main-pane {
    position: relative;
    flex: 1;
    min-width: 0;
    min-height: 0;
    display: flex;
    overflow: hidden;
  }
  .main-pane :global(.tile),
  .main-pane :global(.tile-wrap) {
    flex: 1;
    width: 100%;
    height: 100%;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  /* The main pane fills whatever height the layout gives it, which rarely
     matches a 4:3 crop -- letting the video/avatar keep sizing itself off
     aspect-ratio (as the grid tiles do) let it grow taller than the pane
     and spill out. Filling the box and cropping instead keeps it contained
     here (and in fullscreen, which reuses this same markup). */
  .main-pane :global(video.primary),
  .main-pane :global(.avatar-wrap) {
    width: 100%;
    flex: 1;
    min-height: 0;
    aspect-ratio: unset;
  }
  .expand-btn {
    position: absolute;
    top: 0.6rem;
    right: 0.6rem;
    z-index: 2;
    background: rgba(0, 0, 0, 0.5);
  }
  .sidebar-layout.fullscreen .expand-btn {
    visibility: hidden;
    opacity: 0;
    pointer-events: none;
    transition: opacity 200ms ease;
  }
  .sidebar-layout.fullscreen .expand-btn.revealed {
    visibility: visible;
    opacity: 1;
    pointer-events: auto;
  }
  .side-strip {
    order: -1;
    width: 200px;
    flex-shrink: 0;
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
    overflow-y: auto;
  }
  .sidebar-layout.fullscreen {
    position: fixed;
    inset: 0;
    z-index: 45;
    background: var(--bg);
    padding: 1rem;
  }
  @media (max-width: 640px) and (orientation: portrait) {
    .sidebar-layout.fullscreen { padding: 0; touch-action: none; }
    .sidebar-layout.fullscreen .main-pane :global(.tile .meta) {
      position: absolute;
      inset: 1rem auto auto 3.75rem;
      width: auto;
      max-width: calc(100% - 9rem);
      padding: 0.3rem 0.6rem;
      border-radius: var(--radius-md);
      background: var(--surface);
    }
  }
  /* Left side -- the expand/collapse button lives in the main tile's
     top-right corner, and the strip sliding in from the right used to
     land right on top of it. */
  .sidebar-layout.fullscreen .side-strip {
    position: absolute;
    top: 1rem;
    left: 1rem;
    bottom: 1rem;
    width: 220px;
    transform: translateX(-110%);
    opacity: 0;
    pointer-events: none;
    transition:
      transform 200ms ease,
      opacity 200ms ease;
    background: color-mix(in srgb, var(--surface) 92%, transparent);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    padding: 0.5rem;
    z-index: 2;
  }
  .sidebar-layout.fullscreen .side-strip.revealed {
    transform: translateX(0);
    opacity: 1;
    pointer-events: auto;
  }
  .tile {
    position: relative;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 0.75rem;
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
    align-items: center;
  }
  video.primary {
    width: 100%;
    aspect-ratio: 4 / 3;
    background: black;
    border-radius: 8px;
    object-fit: cover;
  }
  video.pip {
    position: absolute;
    width: 30%;
    aspect-ratio: 4 / 3;
    right: 0.75rem;
    bottom: 2.25rem;
    border-radius: 6px;
    border: 1px solid var(--border);
    object-fit: cover;
  }
  .avatar-wrap {
    width: 100%;
    aspect-ratio: 4 / 3;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--surface-2);
    border-radius: 8px;
  }
  .avatar-wrap :global(.avatar-circle) { font-size: clamp(3rem, 8vw, 5rem); }
  .avatar-wrap :global(.avatar-letter) { font-size: 0.44em; }
  .meta {
    display: flex;
    align-items: center;
    gap: var(--space-1);
    font-size: 0.85rem;
    color: var(--text-dim);
  }
  .muted-badge {
    display: inline-flex;
    color: var(--danger);
  }
  .more-menu {
    position: relative;
  }
  .more-menu .dropdown-menu.up {
    top: auto;
    bottom: calc(100% + var(--space-2));
    right: auto;
    left: 50%;
    transform: translateX(-50%);
    white-space: nowrap;
  }
  .more-menu .dropdown-menu button.copied {
    background: color-mix(in srgb, var(--success) 25%, var(--surface-2));
    border-color: var(--success);
    color: var(--success);
    transition:
      background-color 200ms ease,
      border-color 200ms ease,
      color 200ms ease;
  }
  .controls {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
    justify-content: center;
    align-items: center;
    flex-shrink: 0;
    align-self: center;
    width: max-content;
    max-width: 100%;
    padding: 0.5rem 0.65rem;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-round);
  }
  .controls .call-mic { width: 3.15rem; height: 3.15rem; }
  .fullscreen-controls {
    position: fixed;
    bottom: max(0.75rem, env(safe-area-inset-bottom));
    left: 50%;
    transform: translateX(-50%);
    z-index: 48;
    transition: opacity 160ms ease, transform 160ms ease;
  }
  .fullscreen-controls.controls-hidden {
    opacity: 0;
    transform: translate(-50%, 1.25rem);
    pointer-events: none;
  }
  .reveal-controls {
    position: fixed;
    bottom: max(0.65rem, env(safe-area-inset-bottom));
    left: 50%;
    transform: translateX(-50%) rotate(180deg);
    z-index: 47;
    touch-action: manipulation;
  }
  .mode-badge {
    cursor: pointer;
  }
  .mode-modal {
    align-items: stretch;
  }
  .mode-options {
    display: flex;
    gap: var(--space-3);
  }
  .mode-option {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--space-2);
    padding: var(--space-4);
    background: var(--surface-2);
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
  }
  .mode-option.active {
    border-color: var(--success);
    color: var(--success);
    background: color-mix(in srgb, var(--success) 12%, var(--surface-2));
  }
  .switch-status {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    font-size: 0.9rem;
    color: var(--text-dim);
  }
  .switch-status.success {
    color: var(--success);
  }
  .switch-status.failed {
    color: var(--danger);
  }
  .switch-status.failed span {
    flex: 1;
  }
  .spinner.small {
    width: 1.1rem;
    height: 1.1rem;
    border-width: 2px;
  }

  .reaction-picker {
    flex-direction: row;
    flex-wrap: wrap;
    max-width: min(19rem, calc(100vw - 1rem));
    min-width: 0;
    gap: 0.15rem;
  }
  .reaction {
    width: 2.2rem;
    height: 2.2rem;
    display: grid;
    place-items: center;
    font-size: 1.35rem;
    line-height: 1;
    border-radius: var(--radius-sm);
    padding: 0;
  }
  .reaction:hover { background: var(--surface-2); }
  .reaction-hand { position: relative; }
  .reaction-hand.active { background: var(--accent); }
  .reaction-more { color: var(--text-dim); font-weight: 600; }
  .reaction-emoji-modal { width: min(38rem, 100%); max-height: min(34rem, 90dvh); overflow: auto; }
  :global(.tile-wrap > .hand-badge),
  :global(.tile.self > .hand-badge) {
    position: absolute;
    top: 0.5rem;
    left: 0.5rem;
    font-size: 1.5rem;
    line-height: 1;
    filter: drop-shadow(0 1px 2px rgba(0, 0, 0, 0.5));
    pointer-events: none;
  }
  :global(.tile-wrap > .reaction-float),
  :global(.tile.self > .reaction-float) {
    position: absolute;
    left: 50%;
    bottom: 28%;
    font-size: 2rem;
    line-height: 1;
    pointer-events: none;
    animation: reaction-float 3.2s ease-out forwards;
  }
  @keyframes reaction-float {
    0% { opacity: 0; transform: translate(-50%, 1rem) scale(0.7); }
    15% { opacity: 1; transform: translate(-50%, 0) scale(1.15); }
    30% { transform: translate(-50%, 0) scale(1); }
    100% { opacity: 0; transform: translate(-50%, -3.5rem) scale(1.15); }
  }
</style>
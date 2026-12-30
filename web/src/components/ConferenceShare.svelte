<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type UserSearchResult } from '../lib/api/client'
  import { toDataUrl } from '../lib/qr'
  import { authStore } from '../lib/stores/auth.svelte'
  import { chatStore } from '../lib/stores/chat.svelte'
  import { toastStore } from '../lib/stores/toast.svelte'
  import Avatar from './Avatar.svelte'
  import Icon from './Icon.svelte'

  let { roomCode, onClose }: { roomCode: string; onClose: () => void } = $props()
  const link = $derived(`${location.origin}/#/r/${encodeURIComponent(roomCode)}`)
  let qr = $state('')
  let query = $state('')
  let results = $state<UserSearchResult[]>([])
  let searching = $state(false)
  let sending = $state<string>()
  let sent = $state<string[]>([])
  let error = $state('')

  const candidates = $derived((query.trim().length >= 2 ? results : chatStore.contacts)
    .filter(user => user.username !== authStore.user?.username && !user.isBot))

  onMount(() => { void chatStore.loadContacts().catch(() => {}) })

  $effect(() => {
    const target = link
    let cancelled = false
    void toDataUrl(target).then(url => { if (!cancelled) qr = url }).catch(() => {})
    return () => { cancelled = true }
  })

  $effect(() => {
    const value = query.trim()
    results = []
    searching = value.length >= 2
    if (value.length < 2) return
    let cancelled = false
    const timer = setTimeout(async () => {
      try {
        const users = await api.chat.searchUsers(value.replace(/^@/, ''))
        if (!cancelled) results = users
      } catch {
        if (!cancelled) error = 'Не удалось найти участников'
      } finally {
        if (!cancelled) searching = false
      }
    }, 200)
    return () => { cancelled = true; clearTimeout(timer) }
  })

  async function copy() {
    try {
      await navigator.clipboard.writeText(link)
      toastStore.show({ title: 'Ссылка скопирована' })
    } catch { error = 'Выделите ссылку для копирования' }
  }

  async function send(username: string) {
    if (sending || sent.includes(username)) return
    error = ''
    sending = username
    try {
      const chat = await chatStore.openChat(username, 'direct_cloud')
      await chatStore.sendToChat(chat.id, link)
      sent = [...sent, username]
    } catch { error = 'Не удалось отправить приглашение' }
    finally { sending = undefined }
  }
</script>

<svelte:window onkeydown={(event) => {
  if (event.key === 'Escape') { event.preventDefault(); event.stopImmediatePropagation(); onClose() }
}} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="modal-overlay" onclick={(event) => { if (event.target === event.currentTarget) onClose() }}>
  <div class="card stack conference-share" role="dialog" aria-modal="true" aria-labelledby="share-title">
    <div class="row heading">
      <h2 id="share-title">Пригласить в конференцию</h2>
      <button type="button" class="icon-btn ghost" onclick={onClose} aria-label="Закрыть приглашение"><Icon name="x" size={18} /></button>
    </div>
    {#if qr}<img class="qr" src={qr} alt="QR-код приглашения" width="144" height="144" />{/if}
    <div class="row share-link">
      <input type="text" value={link} readonly aria-label="Ссылка на конференцию" onclick={(event) => event.currentTarget.select()} />
      <button type="button" class="icon-btn ghost" aria-label="Скопировать ссылку" onclick={copy}><Icon name="copy" size={17} /></button>
    </div>
    <input type="search" bind:value={query} aria-label="Найти, кого пригласить" placeholder="Найти человека" />
    <div class="share-contacts">
      {#each candidates as user (user.username)}
        <button type="button" class="ghost share-contact" disabled={Boolean(sending) || sent.includes(user.username)} onclick={() => send(user.username)}>
          <Avatar username={user.username} displayName={user.displayName} src={user.avatar || undefined} />
          <span>{user.displayName || user.username}</span>
          <Icon name={sent.includes(user.username) ? 'check' : 'send'} size={16} />
        </button>
      {/each}
      {#if searching}<p class="hint">Ищем…</p>
      {:else if candidates.length === 0}<p class="hint">Введите имя или @логин</p>{/if}
    </div>
    {#if error}<p role="alert" class="error">{error}</p>{/if}
  </div>
</div>

<style>
  .conference-share { width: min(94vw, 26rem); max-height: 92dvh; overflow-y: auto; }
  .heading { justify-content: space-between; }
  h2 { margin: 0; font-size: 1.15rem; }
  .qr { align-self: center; border: 6px solid white; border-radius: .65rem; }
  .share-link { gap: .35rem; }
  .share-link input { min-width: 0; flex: 1; }
  .share-contacts { max-height: min(240px, 30dvh); overflow-y: auto; }
  .share-contact { display: flex; width: 100%; gap: .6rem; align-items: center; text-align: left; }
  .share-contact span { flex: 1; overflow-wrap: anywhere; }
</style>

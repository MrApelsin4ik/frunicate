<script lang="ts">
  import { onMount, onDestroy } from 'svelte'
  import AdminAndroidReleases from './AdminAndroidReleases.svelte'
  import AdminStorage from './AdminStorage.svelte'
  import { router } from '../lib/stores/router.svelte'
  import { api, type BotView, type InviteView, type UserSummary, type SmtpConfigView, ApiError } from '../lib/api/client'

  let registrationOpen = $state(false)
  let invites = $state<InviteView[]>([])
  let users = $state<UserSummary[]>([])
  let bots = $state<BotView[]>([])
  let newBotUsername = $state('')
  let newBotDisplayName = $state('')
  let newBotToken = $state('')
  let botError = $state('')
  let error = $state('')
  let newInviteLink = $state('')
  let inviteTtlHours = $state(0)
  let inviteMaxUses = $state(1)
  let maxIdleRooms = $state(50)
  let maxAttachmentSizeMB = $state(200)
  let chunkSizeMB = $state(8)
  let broadcastEgress = $state<{ mbps: number; bytesPerSec: number; measuredMbps?: number; profiles: { id: string; label: string; mbps: number }[] }>(
    { mbps: 10, bytesPerSec: 1_250_000, measuredMbps: 10, profiles: [] })
  let egressMbps = $state(10)
  let userSearch = $state('')
  let smtp = $state<SmtpConfigView>({
    host: '',
    port: 587,
    username: '',
    from: '',
    fromName: '',
    useTls: false,
    configured: false,
    hasPassword: false,
  })
  let smtpPassword = $state('')
  let smtpSaved = $state(false)
  let smtpError = $state('')
  let smtpTestRecipient = $state('')
  let smtpTestBusy = $state(false)
  let smtpTestResult = $state('')
  let smtpTestFailed = $state(false)

  const filteredUsers = $derived.by(() => {
    const q = userSearch.trim().toLowerCase()
    if (!q) return users
    return users.filter((u) => u.username.toLowerCase().includes(q) || u.displayName.toLowerCase().includes(q))
  })

  async function refresh() {
    try {
      const [reg, inviteList, userList, rooms, attachmentSize, chunkSize, egress, smtpConfig, botList] = await Promise.all([
        api.admin.getRegistration(),
        api.admin.listInvites(),
        api.admin.listUsers(),
        api.admin.getMaxIdleRooms(),
        api.admin.getMaxAttachmentSize(),
        api.admin.getChunkSize(),
        api.admin.getBroadcastEgress(),
        api.admin.getSmtpConfig(),
        api.admin.bots.list(),
      ])
      registrationOpen = reg.open
      invites = inviteList
      users = userList
      maxIdleRooms = rooms.maxIdleRooms
      maxAttachmentSizeMB = attachmentSize.maxAttachmentSizeMB
      chunkSizeMB = chunkSize.chunkSizeMB
      broadcastEgress = egress
      egressMbps = egress.mbps
      smtp = smtpConfig
      bots = botList
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Не удалось загрузить данные админки'
    }
  }

  async function createBot() {
    const username = newBotUsername.trim()
    if (!username) return
    botError = ''
    try {
      const bot = await api.admin.bots.create(username, newBotDisplayName.trim())
      newBotToken = bot.token
      newBotUsername = ''
      newBotDisplayName = ''
      bots = [...bots, bot]
    } catch (err) {
      botError = err instanceof ApiError ? err.message : 'Не удалось создать бота'
    }
  }

  async function deleteBot(id: number) {
    if (!confirm('Удалить бота? Это необратимо.')) return
    await api.admin.bots.remove(id)
    bots = bots.filter((b) => b.id !== id)
  }

  let regeneratedToken = $state<{ id: number; token: string } | undefined>(undefined)

  async function regenerateBotToken(id: number) {
    const { token } = await api.admin.bots.regenerateToken(id)
    regeneratedToken = { id, token }
  }

  function copyBotToken(token: string) {
    void navigator.clipboard.writeText(token)
  }

  async function saveMaxIdleRooms() {
    await api.admin.setMaxIdleRooms(maxIdleRooms)
  }

  async function saveMaxAttachmentSize() {
    await api.admin.setMaxAttachmentSize(maxAttachmentSizeMB)
  }

  async function saveChunkSize() {
    await api.admin.setChunkSize(chunkSizeMB)
  }

  async function saveBroadcastEgress() {
    const saved = await api.admin.setBroadcastEgress(egressMbps)
    broadcastEgress = { ...broadcastEgress, ...saved }
  }

  async function saveSmtp(e: Event) {
    e.preventDefault()
    smtpError = ''
    try {
      await api.admin.setSmtpConfig({
        host: smtp.host,
        port: smtp.port,
        username: smtp.username,
        password: smtpPassword,
        from: smtp.from,
        fromName: smtp.fromName,
        useTls: smtp.useTls,
      })
      smtpPassword = ''
      smtp = await api.admin.getSmtpConfig()
      smtpSaved = true
      setTimeout(() => (smtpSaved = false), 1500)
    } catch {
      smtpError = 'Не удалось сохранить настройки почты'
    }
  }

  async function testSmtp(e: SubmitEvent) {
    e.preventDefault()
    smtpTestBusy = true
    smtpTestResult = ''
    smtpTestFailed = false
    try {
      await api.admin.testSmtpConfig(smtpTestRecipient.trim())
      smtpTestResult = 'SMTP-сервер принял тестовое письмо.'
    } catch (err) {
      smtpTestFailed = true
      smtpTestResult = err instanceof ApiError ? err.message : 'Не удалось отправить письмо'
    } finally {
      smtpTestBusy = false
    }
  }

  onMount(refresh)

  // Live updates: any message on this socket means "something changed",
  // no diff protocol -- just refetch whatever's currently shown.
  let ws: WebSocket | undefined
  onMount(() => {
    const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
    ws = new WebSocket(`${protocol}//${location.host}/api/admin/ws`)
    ws.onmessage = () => void refresh()
  })
  onDestroy(() => ws?.close())

  async function toggleRegistration() {
    const result = await api.admin.setRegistration(!registrationOpen)
    registrationOpen = result.open
  }

  async function createInvite() {
    const { token } = await api.admin.createInvite(inviteTtlHours * 3600, inviteMaxUses)
    newInviteLink = `${location.origin}/#/register/${token}`
    await refresh()
  }

  async function revoke(token: string) {
    await api.admin.revokeInvite(token)
    await refresh()
  }

  function copyLink() {
    void navigator.clipboard.writeText(newInviteLink)
  }
</script>

<div class="screen admin-screen">
  <div class="row">
    <h1>Админка</h1>
    <button onclick={() => router.navigate('#/')}>Назад</button>
  </div>

  {#if error}<p class="error">{error}</p>{/if}

  <AdminStorage />
  <AdminAndroidReleases />

  <div class="card stack">
    <div class="row">
      <span>Открытая регистрация</span>
      <button onclick={toggleRegistration}>{registrationOpen ? 'Выключить' : 'Включить'}</button>
    </div>
    <div class="field">
      <label for="max-idle-rooms">Макс. простаивающих комнат до массовой очистки</label>
      <input id="max-idle-rooms" type="number" min="0" bind:value={maxIdleRooms} onchange={saveMaxIdleRooms} />
    </div>
    <div class="field">
      <label for="max-attachment-size">Макс. размер файла в чате (МБ)</label>
      <input
        id="max-attachment-size"
        type="number"
        min="1"
        bind:value={maxAttachmentSizeMB}
        onchange={saveMaxAttachmentSize}
      />
    </div>
    <div class="field">
      <label for="chunk-size">Размер части при загрузке крупных файлов (МБ)</label>
      <input id="chunk-size" type="number" min="1" bind:value={chunkSizeMB} onchange={saveChunkSize} />
      <p class="hint">
        Файлы крупнее этого размера загружаются частями -- при обрыве соединения повторно отправляется только
        неудавшаяся часть, а не весь файл.
      </p>
    </div>
    <div class="field">
      <label for="broadcast-egress">Канал для трансляций (Мбит/с)</label>
      <input id="broadcast-egress" type="number" min="1" max="200" bind:value={egressMbps} onchange={saveBroadcastEgress} />
      <p class="hint">
        Общий потолок отдачи сервера для трансляций OBS и встроенных трансляций вместе со зрителями.
        Замер канала этого сервера (5 прогонов): около {broadcastEgress.measuredMbps ?? 10} Мбит/с.
        Профиль доступен только если влезает в потолок: встроенная трансляция не предложит 4K,
        пока потолок ниже 20 Мбит/с, и это честное «нельзя», а не «можно, но поедет рывками».
      </p>
      {#if egressMbps > (broadcastEgress.measuredMbps ?? 10)}
        <p class="hint warn">
          Потолок выше измеренного канала. Профили станут доступны, но реальная отдача больше
          {broadcastEgress.measuredMbps ?? 10} Мбит/с не пойдёт — поток будет рваться.
        </p>
      {/if}
      {#if broadcastEgress.profiles.length}
        <ul class="egress-profiles">
          {#each broadcastEgress.profiles as profile (profile.id)}
            {@const fits = profile.mbps <= broadcastEgress.mbps}
            {@const count = Math.floor(broadcastEgress.mbps / profile.mbps)}
            <li class:disabled={!fits}>
              <span>{profile.label}</span>
              <span class="mono">{profile.mbps} Мбит/с</span>
              <span class="hint">{fits ? `до ${count} поток(ов)` : 'не влезает'}</span>
            </li>
          {/each}
        </ul>
      {/if}
    </div>
  </div>

  <div class="card stack">
    <h3>Почта (SMTP)</h3>
    <p class="hint">
      Нужна для привязки почты аккаунтов, сброса пароля и двухфакторки по почте. Без настроенного SMTP эти функции
      недоступны пользователям.
    </p>
    <form class="stack" onsubmit={saveSmtp}>
      <div class="row">
        <div class="field" style="flex: 2">
          <label for="smtp-host">Хост</label>
          <input id="smtp-host" type="text" bind:value={smtp.host} placeholder="smtp.example.com" />
        </div>
        <div class="field" style="flex: 1">
          <label for="smtp-port">Порт</label>
          <input id="smtp-port" type="number" min="1" max="65535" bind:value={smtp.port} />
        </div>
      </div>
      <div class="row">
        <div class="field" style="flex: 1">
          <label for="smtp-username">Логин</label>
          <input id="smtp-username" type="text" bind:value={smtp.username} />
        </div>
        <div class="field" style="flex: 1">
          <label for="smtp-password">Пароль {smtp.hasPassword ? '(оставьте пустым, чтобы не менять)' : ''}</label>
          <input id="smtp-password" type="password" bind:value={smtpPassword} />
        </div>
      </div>
      <div class="row">
        <div class="field" style="flex: 1">
          <label for="smtp-from">Адрес отправителя</label>
          <input id="smtp-from" type="email" bind:value={smtp.from} placeholder="noreply@example.com" />
        </div>
        <div class="field" style="flex: 1">
          <label for="smtp-from-name">Имя отправителя</label>
          <input id="smtp-from-name" type="text" bind:value={smtp.fromName} placeholder="Frunicate" />
        </div>
      </div>
      <div class="row">
        <span>Прямой TLS (порт 465)</span>
        <input type="checkbox" bind:checked={smtp.useTls} />
      </div>
      <div><button class="primary" type="submit">Сохранить</button></div>
      {#if smtpSaved}<p class="hint">Сохранено.</p>{/if}
      {#if smtpError}<p class="error">{smtpError}</p>{/if}
    </form>
    <form class="stack smtp-test" onsubmit={testSmtp}>
      <div class="field">
        <label for="smtp-test-to">Получатель тестового письма</label>
        <input id="smtp-test-to" type="email" bind:value={smtpTestRecipient} placeholder="name@example.com" required />
      </div>
      <div>
        <button type="submit" disabled={smtpTestBusy || !smtp.configured}>
          {smtpTestBusy ? 'Отправляем…' : 'Отправить тестовое письмо'}
        </button>
      </div>
      {#if smtpTestResult}<p class:error={smtpTestFailed} class:hint={!smtpTestFailed} role="status">{smtpTestResult}</p>{/if}
    </form>
  </div>

  <div class="card stack">
    <h3>Приглашения</h3>
    <div class="row invite-fields">
      <div class="field" style="flex: 1">
        <label for="invite-ttl">Срок действия (часов, 0 — бессрочно)</label>
        <input id="invite-ttl" type="number" min="0" bind:value={inviteTtlHours} />
      </div>
      <div class="field" style="flex: 1">
        <label for="invite-uses">Количество применений (0 — без лимита)</label>
        <input id="invite-uses" type="number" min="0" bind:value={inviteMaxUses} />
      </div>
    </div>
    <button class="primary" onclick={createInvite}>Создать ссылку</button>
    {#if newInviteLink}
      <div class="row">
        <input type="text" readonly value={newInviteLink} />
        <button onclick={copyLink}>Копировать</button>
      </div>
    {/if}
    {#each invites as invite (invite.token)}
      {@const exhausted = invite.maxUses !== 0 && invite.useCount >= invite.maxUses}
      <div class="row">
        <span class="hint">
          {invite.token.slice(0, 10)}…
          использований: {invite.useCount}/{invite.maxUses || '∞'}
          {#if invite.expiresAt}· до {invite.expiresAt}{/if}
          {#if exhausted}(исчерпано){/if}
        </span>
        <button onclick={() => revoke(invite.token)}>Отозвать</button>
      </div>
    {/each}
  </div>

  <div class="card stack">
    <h3>Пользователи</h3>
    <input type="text" placeholder="Поиск по имени или логину…" bind:value={userSearch} />
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>Имя</th>
            <th>Логин</th>
            <th>Роль</th>
          </tr>
        </thead>
        <tbody>
          {#each filteredUsers as u (u.username)}
            <tr>
              <td>{u.displayName}</td>
              <td>@{u.username}</td>
              <td>{u.isAdmin ? 'Админ' : 'Пользователь'}</td>
            </tr>
          {:else}
            <tr>
              <td colspan="3" class="hint">Ничего не найдено</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  </div>

  <div class="card stack">
    <h3>Боты</h3>
    <p class="hint">
      Бот — обычный аккаунт без пароля, который вместо этого использует токен для Bot API (отправка сообщений и
      получение новых через опрос). Добавьте его как контакт по логину, чтобы начать переписку.
    </p>
    <div class="row invite-fields">
      <div class="field" style="flex: 1">
        <label for="bot-username">Логин бота</label>
        <input id="bot-username" type="text" bind:value={newBotUsername} placeholder="mybot" />
      </div>
      <div class="field" style="flex: 1">
        <label for="bot-display-name">Отображаемое имя</label>
        <input id="bot-display-name" type="text" bind:value={newBotDisplayName} placeholder="My Bot" />
      </div>
    </div>
    <button class="primary" onclick={createBot} disabled={!newBotUsername.trim()}>Создать бота</button>
    {#if botError}<p class="error">{botError}</p>{/if}
    {#if newBotToken}
      <div class="row">
        <input type="text" readonly value={newBotToken} />
        <button onclick={() => copyBotToken(newBotToken)}>Копировать</button>
      </div>
      <p class="hint">Токен показывается только один раз — сохраните его сейчас.</p>
    {/if}
    {#each bots as bot (bot.id)}
      <div class="row">
        <span class="hint">{bot.displayName} (@{bot.username})</span>
        <button onclick={() => regenerateBotToken(bot.id)}>Новый токен</button>
        <button class="danger" onclick={() => deleteBot(bot.id)}>Удалить</button>
      </div>
      {#if regeneratedToken?.id === bot.id}
        <div class="row">
          <input type="text" readonly value={regeneratedToken.token} />
          <button onclick={() => copyBotToken(regeneratedToken!.token)}>Копировать</button>
        </div>
        <p class="hint">Новый токен показывается только один раз — старый больше не работает.</p>
      {/if}
    {:else}
      <p class="hint">Боты ещё не созданы.</p>
    {/each}
  </div>
</div>

<style>
  .admin-screen {
    width: 100%;
    max-width: 900px;
  }
  .row > .field { min-width: 0; }
  .row > input[type='text'] { min-width: 0; }
  .row > .hint { overflow-wrap: anywhere; }
  .egress-profiles { margin: 0.4rem 0 0; padding: 0; list-style: none; display: grid; gap: 0.25rem; }
  .egress-profiles li {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
    gap: 0.5rem;
    align-items: baseline;
    font-size: 0.85rem;
  }
  .egress-profiles li.disabled { opacity: 0.45; }
  .egress-profiles .hint { text-align: right; }
  .hint.warn { color: var(--warning, #d9a441); }
  .smtp-test {
    padding-top: var(--space-3);
    border-top: 1px solid var(--border);
  }
  .invite-fields {
    align-items: stretch;
  }
  .invite-fields .field {
    justify-content: flex-end;
  }
  .invite-fields .field label {
    min-height: 2.3em;
  }
  .table-wrap {
    overflow-x: auto;
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.9rem;
  }
  th,
  td {
    text-align: left;
    padding: 0.55em 0.7em;
    border-bottom: 1px solid var(--border);
    white-space: nowrap;
  }
  th {
    color: var(--text-dim);
    font-weight: 500;
    font-size: 0.8rem;
    text-transform: uppercase;
    letter-spacing: 0.03em;
  }
  tbody tr:hover {
    background: var(--surface-2);
  }
</style>

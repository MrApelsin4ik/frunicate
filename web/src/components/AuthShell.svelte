<script lang="ts">
  import type { Snippet } from 'svelte'
  let { title, children }: { title: string; children: Snippet } = $props()
</script>

<main class="auth-shell">
  <section class="auth-card" aria-labelledby="auth-title">
    <header>
      <img src="/icon-192.png" alt="" width="64" height="64" />
      <h1 id="auth-title">{title}</h1>
    </header>
    {@render children()}
    <a class="app-download-link android-auth" href="/download">Скачать приложение</a>
  </section>
</main>

<style>
  .android-auth { justify-content: center; }
  .auth-shell {
    display: grid;
    place-items: center;
    min-height: var(--app-height);
    padding: 1.25rem;
  }
  .auth-card {
    display: grid;
    gap: 0.7rem;
    width: min(100%, 22rem);
  }
  header {
    display: grid;
    justify-items: center;
    gap: 1.25rem;
    margin-bottom: 0.8rem;
    text-align: center;
  }
  h1 { font-size: clamp(1.55rem, 5vw, 1.9rem); margin: 0; }
  img { display: block; width: 5.25rem; height: 5.25rem; border-radius: 1.4rem; }
  .auth-card :global(form) { display: grid; gap: 0.85rem; }
  .auth-card :global(.field) { gap: 0.35rem; }
  .auth-card :global(input:not([type='checkbox'])) { min-height: 3.1rem; width: 100%; border-radius: var(--radius-md); }
  .auth-card :global(button.primary) { min-height: 3rem; border-radius: var(--radius-md); }
  .auth-card :global(.auth-secondary) {
    border: 0;
    background: transparent;
    color: var(--accent-bright);
    min-height: 2.5rem;
  }
  .auth-card :global(.auth-secondary:hover) { background: var(--surface-2); }
  .auth-card :global(p) { margin: 0; }
</style>

<script lang="ts">
  // Демо-режим: баннер показывается, если сборка собрана с VITE_DEMO=1.
  const demo = import.meta.env.VITE_DEMO === '1'
</script>

{#if demo}
  <div class="demo-banner" role="status">
    <strong>Демо-версия.</strong>
    Сообщения, вложения и учётные записи старше 24 часов удаляются автоматически; файлы могут быть
    недоступны. Не используйте для реальных данных.
  </div>
{/if}

<style>
  .demo-banner {
    flex: 0 0 auto;
    padding: 0.55rem 0.9rem;
    font-size: 0.82rem;
    line-height: 1.35;
    color: #3a2a00;
    background: #ffe9a8;
    border-bottom: 1px solid #e0c46a;
    text-align: center;
  }
  .demo-banner strong {
    font-weight: 700;
  }
</style>

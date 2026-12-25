<script>
  // The frame of the pages that create something.
  let { title, children } = $props();
</script>

<main class="page">
  <div class="page-hd line"><h1>{title}</h1></div>
  <div class="form">{@render children()}</div>
</main>

<style>
  .form {
    display: grid;
    gap: 12px;
    max-width: 48rem;
  }
</style>

// waitUntilBack waits for cactusTrade to answer again after a restart (or an upgrade, R84),
// then reloads the page so it runs the version the server now serves.
export async function waitUntilBack(timeoutMs = 120_000, pauseMs = 1500): Promise<void> {
  const start = Date.now();
  await new Promise((r) => setTimeout(r, 2000));
  for (;;) {
    try {
      const res = await fetch("/healthz", { cache: "no-store" });
      if (res.ok) break;
    } catch { /* still down */ }
    if (Date.now() - start > timeoutMs) throw new Error("cactusTrade did not come back within two minutes; check its logs.");
    await new Promise((r) => setTimeout(r, pauseMs));
  }
  window.location.reload();
}

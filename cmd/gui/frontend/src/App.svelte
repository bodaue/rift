<script lang="ts">
  import { onMount } from "svelte";
  import { Events } from "@wailsio/runtime";
  import { Bridge } from "../bindings/github.com/bodaue/rift/cmd/gui";

  interface Profile { id: string; name: string; protocol: string; server: string; port: number; }
  interface Status { state: string; activeProfileId: string; message: string; exitIp: string; }
  interface Stats { uplinkTotal: number; downlinkTotal: number; uplinkSpeed: number; downlinkSpeed: number; }
  interface Settings { dnsRemote: string; dnsDirect: string; fakeip: boolean; splitRu: boolean; tunStack: string; tunEnabled: boolean; autostart: boolean; }

  let status = $state<Status>({ state: "disconnected", activeProfileId: "", message: "", exitIp: "" });
  let stats = $state<Stats>({ uplinkTotal: 0, downlinkTotal: 0, uplinkSpeed: 0, downlinkSpeed: 0 });
  let profiles = $state<Profile[]>([]);
  let selectedId = $state("");
  let uri = $state("");
  let busy = $state(false);
  let error = $state("");
  let adding = $state(false);

  let showSettings = $state(false);
  let savingSettings = $state(false);
  let settings = $state<Settings>({ dnsRemote: "1.1.1.1", dnsDirect: "1.1.1.1", fakeip: true, splitRu: false, tunStack: "gvisor", tunEnabled: false, autostart: false });

  interface Conn { host: string; dest: string; network: string; outbound: string; upSpeed: number; downSpeed: number; }
  let showConns = $state(false);
  let connections = $state<Conn[]>([]);

  interface ConnGroup { host: string; network: string; outbound: string; count: number; upSpeed: number; downSpeed: number; }
  const connGroups = $derived.by(() => {
    const m = new Map<string, ConnGroup>();
    for (const c of connections) {
      const host = c.host || c.dest;
      let g = m.get(host);
      if (!g) { g = { host, network: c.network, outbound: c.outbound, count: 0, upSpeed: 0, downSpeed: 0 }; m.set(host, g); }
      g.count++;
      g.upSpeed += c.upSpeed || 0;
      g.downSpeed += c.downSpeed || 0;
      if (g.network !== c.network) g.network = "tcp+udp";
      if (g.outbound !== c.outbound) g.outbound = "mixed";
    }
    return [...m.values()].sort((a, b) => (b.downSpeed + b.upSpeed) - (a.downSpeed + a.upSpeed));
  });

  let autoTried = false;
  let synced = false;

  const st = $derived(status.state);
  const connected = $derived(st === "connected");
  const transitioning = $derived(st === "connecting");
  const active = $derived(profiles.find((p) => p.id === status.activeProfileId));

  const accent = $derived(
    st === "connected" ? "#d6a86a" :
    st === "connecting" ? "#e3b271" :
    st === "error" ? "#d9685a" : "#6e6c7a"
  );

  const label = $derived(
    st === "connected" ? "Подключено" :
    st === "connecting" ? "Подключение…" :
    st === "error" ? "Ошибка" : "Подключиться"
  );

  async function refresh() {
    try {
      profiles = await Bridge.ListProfiles();
      if (!selectedId && profiles.length) selectedId = profiles[0].id;
      status = await Bridge.GetStatus();
      settings = await Bridge.GetSettings();
    } catch (_) {
    }
  }

  onMount(() => {
    refresh();
    const offStatus = Events.On("status", async (e: any) => {
      status = e.data;
      if (synced) return;
      try {
        profiles = await Bridge.ListProfiles();
        if (!selectedId && profiles.length) selectedId = profiles[0].id;
        settings = await Bridge.GetSettings();
        synced = true;
      } catch (_) {
        return;
      }
      // Автоподключение — только по стартовому статусу демона; событие
      // «disconnected» после ручного отключения запускать его не должно.
      if (settings.autostart && !autoTried && selectedId && status.state === "disconnected") {
        autoTried = true;
        toggle();
      }
    });
    const offStats = Events.On("stats", (e: any) => { stats = e.data; });
    const offConns = Events.On("connections", (e: any) => { connections = e.data?.connections ?? []; });
    return () => { offStatus?.(); offStats?.(); offConns?.(); };
  });

  async function toggle() {
    if (busy) return;
    error = "";
    busy = true;
    try {
      if (connected || transitioning) {
        status = await Bridge.Disconnect();
      } else {
        if (!selectedId) { error = "Сначала выбери сервер"; return; }
        status = await Bridge.Connect(selectedId);
      }
    } catch (e: any) {
      error = humanErr(e);
    } finally {
      busy = false;
    }
  }

  async function addProfile() {
    error = "";
    const value = uri.trim();
    if (!value) return;
    busy = true;
    try {
      const p = await Bridge.AddProfile(value);
      uri = "";
      adding = false;
      await refresh();
      selectedId = p.id;
    } catch (e: any) {
      error = humanErr(e);
    } finally {
      busy = false;
    }
  }

  function startAdd() {
    adding = true;
    error = "";
  }

  function cancelAdd() {
    adding = false;
    uri = "";
    error = "";
  }

  function autofocus(node: HTMLInputElement) {
    node.focus();
  }

  async function remove(id: string) {
    try {
      await Bridge.RemoveProfile(id);
      if (selectedId === id) selectedId = "";
      await refresh();
    } catch (_) {
    }
  }

  async function openSettings() {
    try { settings = await Bridge.GetSettings(); } catch (_) {}
    showSettings = true;
  }

  async function saveSettings() {
    savingSettings = true;
    error = "";
    try {
      settings = await Bridge.UpdateSettings(settings);
      showSettings = false;
    } catch (e: any) {
      error = humanErr(e);
    } finally {
      savingSettings = false;
    }
  }

  function humanErr(e: any): string {
    const m = String(e?.message ?? e ?? "");
    if (m.includes("connection refused") || m.includes("no such file") || m.includes("ECONNREFUSED")) {
      return "Демон riftd не запущен";
    }
    if (m.includes("operation not permitted") || m.includes("TUNSETIFF")) {
      return "Нет прав на TUN — выполни «task install» один раз";
    }
    if (m.includes("file exists")) {
      return "Конфликт маршрутов — выключи другой VPN (Karing) и переподключись";
    }
    return m || "Что-то пошло не так";
  }

  function fmtSpeed(b: number): string {
    const u = ["Б/с", "КБ/с", "МБ/с", "ГБ/с"];
    let i = 0;
    let v = b || 0;
    while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
    return `${v.toFixed(i ? 1 : 0)} ${u[i]}`;
  }
</script>

<main class="app" style="--accent: {accent}">
  <header class="head">
    <div class="brand">
      <svg class="brand-mark" viewBox="0 0 100 100" fill="none" stroke="currentColor" stroke-width="7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <path d="M40 50 V26 H58 Q72 26 72 40 Q72 50 58 50" />
        <path d="M44 78 V54 L72 78" />
      </svg>
      <span>Rift</span>
    </div>
    <div class="head-right">
      <div class="dot" class:on={connected} class:warn={transitioning}></div>
      <button class="gear" title="Соединения" onclick={() => (showConns = true)} aria-label="Соединения">⇅</button>
      <button class="gear" title="Настройки" onclick={openSettings} aria-label="Настройки">⚙</button>
    </div>
  </header>

  <section class="hero">
    <button class="portal-btn" onclick={toggle} disabled={busy}>
      <span class="portal-ring" class:pulse={transitioning} class:live={connected}></span>
      <span class="portal-ring r2"></span>
      <span class="portal-core">
        <span class="portal-label">{label}</span>
        {#if active}<span class="portal-sub">{active.name}</span>{/if}
      </span>
    </button>

    <div class="status-line">{status.message || "Готов к подключению"}</div>
    {#if status.exitIp}<div class="exit-ip">IP: {status.exitIp}</div>{/if}
  </section>

  <section class="stats">
    <div class="stat"><span class="arrow">↓</span>{fmtSpeed(stats.downlinkSpeed)}</div>
    <div class="stat"><span class="arrow up">↑</span>{fmtSpeed(stats.uplinkSpeed)}</div>
  </section>

  <section class="servers">
    <div class="servers-head">Серверы</div>
    {#if profiles.length === 0}
      <div class="empty">Пока пусто — добавь сервер ниже</div>
    {:else}
      <ul class="list">
        {#each profiles as p (p.id)}
          <li class="row" class:sel={p.id === selectedId}>
            <button class="row-pick" onclick={() => (selectedId = p.id)}>
              <span class="row-name">{p.name}</span>
              <span class="row-sub">{p.protocol} · {p.server}:{p.port}</span>
            </button>
            <button class="del" title="Удалить" onclick={() => remove(p.id)}>✕</button>
          </li>
        {/each}
      </ul>
    {/if}

    {#if adding}
      <div class="add">
        <input
          class="inp"
          bind:value={uri}
          placeholder="vless://… ссылка"
          autocomplete="off"
          spellcheck="false"
          use:autofocus
          onkeydown={(e) => { if (e.key === "Enter") addProfile(); else if (e.key === "Escape") cancelAdd(); }}
        />
        <button class="add-btn" onclick={addProfile} disabled={busy || !uri.trim()}>＋</button>
        <button class="add-cancel" title="Отмена" onclick={cancelAdd}>✕</button>
      </div>
    {:else}
      <button class="add-card" onclick={startAdd}>＋ Добавить сервер</button>
    {/if}
  </section>

  {#if error}<div class="toast">{error}</div>{/if}

  {#if showSettings}
    <div class="settings-overlay">
      <div class="settings-card">
        <div class="settings-head">
          <span>Настройки</span>
          <button class="gear" onclick={() => (showSettings = false)} aria-label="Закрыть">✕</button>
        </div>

        <label class="toggle-row">
          <span>TUN</span>
          <span class="sw"><input type="checkbox" bind:checked={settings.tunEnabled} /><span class="sw-track"></span></span>
        </label>
        <label class="toggle-row">
          <span>Автозапуск</span>
          <span class="sw"><input type="checkbox" bind:checked={settings.autostart} /><span class="sw-track"></span></span>
        </label>

        <label class="field">
          <span class="field-label">DNS через прокси (DoH)</span>
          <input class="inp" bind:value={settings.dnsRemote} placeholder="1.1.1.1" spellcheck="false" />
        </label>
        <label class="field">
          <span class="field-label">DNS прямой</span>
          <input class="inp" bind:value={settings.dnsDirect} placeholder="1.1.1.1" spellcheck="false" />
        </label>

        <label class="toggle-row">
          <span>FakeIP</span>
          <span class="sw"><input type="checkbox" bind:checked={settings.fakeip} /><span class="sw-track"></span></span>
        </label>
        <label class="toggle-row">
          <span>РФ напрямую (split-tunnel)</span>
          <span class="sw"><input type="checkbox" bind:checked={settings.splitRu} /><span class="sw-track"></span></span>
        </label>

        <label class="field">
          <span class="field-label">TUN-стек</span>
          <select class="inp" bind:value={settings.tunStack}>
            <option value="gvisor">gVisor (надёжный, дефолт)</option>
            <option value="system">system (быстрый)</option>
            <option value="mixed">mixed (TCP gVisor + UDP system)</option>
          </select>
        </label>

        <button class="save-btn" onclick={saveSettings} disabled={savingSettings}>
          {savingSettings ? "Сохраняю…" : "Сохранить"}
        </button>
        <div class="settings-hint">Применится при следующем подключении.</div>
      </div>
    </div>
  {/if}

  {#if showConns}
    <div class="settings-overlay">
      <div class="conns-card">
        <div class="settings-head">
          <span>Соединения</span>
          <button class="gear" onclick={() => (showConns = false)} aria-label="Закрыть">✕</button>
        </div>
        {#if connGroups.length === 0}
          <div class="empty">Нет активных соединений</div>
        {:else}
          <ul class="conn-list">
            {#each connGroups as g}
              <li class="conn-row">
                <div class="conn-main">
                  <div class="conn-host">{g.host}</div>
                  <div class="conn-sub">
                    <span class="badge" class:direct={g.outbound === "direct"}>{g.outbound || "—"}</span>
                    {g.network}{#if g.count > 1} · ×{g.count}{/if}
                  </div>
                </div>
                <div class="conn-speed">
                  <span class="s-down">↓ {fmtSpeed(g.downSpeed)}</span>
                  <span class="s-up">↑ {fmtSpeed(g.upSpeed)}</span>
                </div>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>
  {/if}
</main>

<style>
  .app {
    height: 100vh;
    display: flex;
    flex-direction: column;
    padding: 18px 20px 20px;
    gap: 14px;
  }

  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 20px;
    font-weight: 700;
    letter-spacing: 0.5px;
    color: var(--brand);
  }
  .brand-mark {
    width: 22px;
    height: 22px;
    flex-shrink: 0;
  }
  .head-right {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .dot {
    width: 9px;
    height: 9px;
    border-radius: 50%;
    background: #4b4d60;
    transition: 0.3s;
  }
  .dot.on { background: var(--brand); box-shadow: 0 0 12px var(--brand); }
  .dot.warn { background: #e3b271; box-shadow: 0 0 12px #e3b271; }
  .gear {
    border: none;
    background: transparent;
    color: var(--muted);
    cursor: pointer;
    font-size: 17px;
    line-height: 1;
    padding: 2px;
    border-radius: 6px;
    transition: 0.2s;
  }
  .gear:hover { color: var(--text); }

  .hero {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 12px;
    margin-top: 6px;
  }

  .portal-btn {
    position: relative;
    width: 184px;
    height: 184px;
    border: none;
    background: transparent;
    cursor: pointer;
    display: grid;
    place-items: center;
    -webkit-tap-highlight-color: transparent;
    transition: transform 0.1s;
  }
  .portal-btn:disabled { cursor: default; }
  .portal-btn:active { transform: scale(0.98); }

  .portal-ring {
    position: absolute;
    inset: 0;
    border-radius: 50%;
    border: 1.5px solid color-mix(in srgb, var(--accent) 60%, transparent);
    background: color-mix(in srgb, var(--accent) 13%, transparent);
    box-shadow: 0 0 48px -12px var(--accent), inset 0 0 30px -14px var(--accent);
    transition: border-color 0.4s, box-shadow 0.4s, background 0.4s;
  }
  .portal-ring.r2 {
    inset: 14px;
    opacity: 0.4;
    border-style: dashed;
    background: transparent;
    box-shadow: none;
  }
  .portal-ring.pulse { animation: rift-pulse 1.5s ease-in-out infinite; }
  .portal-ring.live { animation: rift-breathe 3s ease-in-out infinite; }

  .portal-core {
    position: relative;
    z-index: 1;
    width: 132px;
    height: 132px;
    border-radius: 50%;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 4px;
    background: var(--core);
    border: 1px solid color-mix(in srgb, var(--accent) 30%, var(--border));
  }
  .portal-label { font-size: 15px; font-weight: 600; color: var(--text); }
  .portal-sub {
    font-size: 11px;
    color: var(--muted);
    max-width: 104px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .status-line {
    font-size: 13px;
    color: var(--muted2);
    text-align: center;
    min-height: 18px;
    padding: 0 10px;
  }
  .exit-ip { font-size: 12px; color: var(--muted); font-variant-numeric: tabular-nums; }

  .stats { display: flex; gap: 10px; justify-content: center; }
  .stat {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 13px;
    color: var(--muted2);
    font-variant-numeric: tabular-nums;
    background: var(--panel);
    border: 1px solid var(--border);
    padding: 6px 12px;
    border-radius: 10px;
    min-width: 96px;
    justify-content: center;
  }
  .arrow { color: var(--brand); font-weight: 700; }
  .arrow.up { color: var(--muted2); }

  .servers {
    flex: 1;
    display: flex;
    flex-direction: column;
    min-height: 0;
    gap: 8px;
    margin-top: 2px;
  }
  .servers-head {
    font-size: 12px;
    text-transform: uppercase;
    letter-spacing: 1px;
    color: var(--muted);
  }
  .empty { font-size: 13px; color: var(--muted); text-align: center; padding: 18px 0; }

  .list {
    list-style: none;
    margin: 0;
    padding: 0;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 6px;
    flex: 1;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 9px 11px;
    border-radius: 11px;
    background: var(--panel);
    border: 1px solid transparent;
    transition: 0.2s;
  }
  .row:hover { background: color-mix(in srgb, var(--panel) 88%, #ffffff); }
  .row.sel {
    border-color: var(--brand);
    background: var(--brand-soft);
  }
  .row-pick {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
    background: transparent;
    border: none;
    cursor: pointer;
    padding: 0;
    text-align: left;
    color: inherit;
    font: inherit;
  }
  .row-name {
    font-size: 14px;
    color: var(--text);
    min-width: 0;
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .row-sub {
    font-size: 11px;
    color: var(--muted);
    min-width: 0;
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .del {
    border: none;
    background: transparent;
    color: var(--muted);
    cursor: pointer;
    font-size: 13px;
    padding: 4px 6px;
    border-radius: 6px;
    transition: 0.2s;
  }
  .del:hover { color: var(--danger); background: color-mix(in srgb, var(--danger) 12%, transparent); }

  .add { display: flex; gap: 8px; }
  .add-card {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    padding: 11px;
    border-radius: 11px;
    border: 1.5px dashed color-mix(in srgb, var(--brand) 45%, transparent);
    background: transparent;
    color: var(--brand);
    font-size: 13px;
    font-weight: 500;
    cursor: pointer;
    font-family: inherit;
    transition: 0.2s;
  }
  .add-card:hover {
    background: var(--brand-soft);
    border-color: color-mix(in srgb, var(--brand) 65%, transparent);
  }
  .add-cancel {
    border: none;
    background: var(--panel);
    color: var(--muted);
    border-radius: 10px;
    width: 38px;
    cursor: pointer;
    font-size: 14px;
    transition: 0.2s;
  }
  .add-cancel:hover { color: var(--text); }
  .inp {
    flex: 1;
    width: 100%;
    background: var(--panel2);
    border: 1px solid var(--border);
    border-radius: 10px;
    padding: 9px 12px;
    color: var(--text);
    font-size: 13px;
    outline: none;
    -webkit-user-select: text;
    user-select: text;
  }
  .inp:focus { border-color: var(--brand); }
  .inp::placeholder { color: var(--muted); }
  .add-btn {
    border: none;
    border-radius: 10px;
    width: 40px;
    cursor: pointer;
    font-size: 18px;
    color: #191a22;
    background: var(--brand);
    transition: 0.2s;
  }
  .add-btn:disabled { opacity: 0.4; cursor: default; }
  .add-btn:not(:disabled):hover { filter: brightness(1.08); }

  .toast {
    position: fixed;
    left: 50%;
    bottom: 18px;
    z-index: 200;
    transform: translateX(-50%);
    background: color-mix(in srgb, var(--danger) 16%, transparent);
    border: 1px solid color-mix(in srgb, var(--danger) 45%, transparent);
    color: #f1c4bd;
    font-size: 12.5px;
    padding: 8px 14px;
    border-radius: 10px;
    animation: rift-rise 0.25s ease;
    max-width: 90%;
    text-align: center;
  }

  .settings-overlay {
    position: fixed;
    inset: 0;
    z-index: 100;
    background: rgba(10, 10, 15, 0.62);
    backdrop-filter: blur(4px);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 20px;
    animation: rift-fade 0.2s ease;
  }
  .settings-card {
    width: 100%;
    max-width: 340px;
    background: var(--panel2);
    border: 1px solid var(--border);
    border-radius: 16px;
    padding: 18px;
    display: flex;
    flex-direction: column;
    gap: 12px;
    box-shadow: 0 20px 60px -20px #000;
  }
  .settings-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 16px;
    font-weight: 600;
    color: var(--text);
  }
  .field { display: flex; flex-direction: column; gap: 5px; }
  .field-label { font-size: 12px; color: var(--muted); }
  .toggle-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 13px;
    color: var(--muted2);
    padding: 4px 0;
    cursor: pointer;
  }
  .sw { position: relative; width: 42px; height: 24px; flex-shrink: 0; }
  .sw input {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    margin: 0;
    opacity: 0;
    cursor: pointer;
    z-index: 1;
  }
  .sw-track {
    position: absolute;
    inset: 0;
    border-radius: 999px;
    background: rgba(255, 255, 255, 0.12);
    transition: background 0.2s;
    pointer-events: none;
  }
  .sw-track::after {
    content: "";
    position: absolute;
    top: 3px;
    left: 3px;
    width: 18px;
    height: 18px;
    border-radius: 50%;
    background: #fff;
    transition: left 0.2s;
  }
  .sw input:checked ~ .sw-track { background: var(--brand); }
  .sw input:checked ~ .sw-track::after { left: 21px; }
  select.inp { cursor: pointer; }
  .save-btn {
    margin-top: 4px;
    border: none;
    border-radius: 10px;
    padding: 10px;
    cursor: pointer;
    font-size: 14px;
    font-weight: 600;
    color: #191a22;
    background: var(--brand);
    transition: 0.2s;
  }
  .save-btn:disabled { opacity: 0.5; cursor: default; }
  .save-btn:not(:disabled):hover { filter: brightness(1.08); }
  .settings-hint { font-size: 11px; color: var(--muted); text-align: center; }

  .conns-card {
    width: 100%;
    max-width: 370px;
    max-height: 82vh;
    background: var(--panel2);
    border: 1px solid var(--border);
    border-radius: 16px;
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 10px;
    box-shadow: 0 20px 60px -20px #000;
  }
  .conn-list {
    list-style: none;
    margin: 0;
    padding: 0;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .conn-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 8px 10px;
    border-radius: 10px;
    background: var(--panel);
  }
  .conn-main { min-width: 0; flex: 1; }
  .conn-host {
    font-size: 13px;
    color: var(--text);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .conn-sub {
    font-size: 10.5px;
    color: var(--muted);
    display: flex;
    align-items: center;
    gap: 6px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .badge {
    font-size: 9.5px;
    text-transform: uppercase;
    letter-spacing: 0.4px;
    padding: 1px 6px;
    border-radius: 6px;
    background: var(--brand-soft);
    color: var(--brand);
    flex-shrink: 0;
  }
  .badge.direct { background: rgba(255, 255, 255, 0.07); color: var(--muted2); }
  .conn-speed {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    font-size: 11px;
    font-variant-numeric: tabular-nums;
    flex-shrink: 0;
  }
  .s-down { color: var(--brand); }
  .s-up { color: var(--muted2); }
</style>

/* Nebula Installer UI.
 *
 * The file talks to Go through the Wails bindings that are injected into the
 * window: window.go.main.App.<Method>() for calls and window.runtime.EventsOn
 * for events. When the same page is opened in a plain browser (design review)
 * the bindings are missing and a small mock keeps every screen reachable.
 */
(() => {
  "use strict";

  /* ---------- i18n ---------- */

  const I18N = {
    en: {
      subtitle: "Minecraft Java Edition 1.8.9 · Forge",
      installFolder: "Install folder",
      browse: "Browse",
      shortcut: "Create a desktop shortcut",
      install: "Install",
      cancel: "Cancel",
      cancelling: "Cancelling…",
      close: "Close",
      launch: "Launch Nebula",
      openFolder: "Open folder",
      openLogs: "Open logs",
      retry: "Try again",
      reinstall: "Install again",
      latest: "Latest",
      installedVersion: "Version {v} is already installed — installing again repairs it.",
      notInstalled: "Nothing is installed here yet.",
      doneTitle: "Nebula Client is installed",
      doneSub: "Version {v} · {n} files · {size}",
      errorTitle: "Installation failed",
      errorCancelled: "Installation cancelled.",
      warning: "Finished with warnings: {v}",
      stage: {
        prepare: "Preparing",
        manifest: "Reading release manifest",
        download: "Downloading Nebula Client",
        verify: "Verifying SHA-256 checksum",
        decrypt: "Decrypting package",
        extract: "Installing files",
        commit: "Finishing installation",
        shortcut: "Creating desktop shortcut",
        cleanup: "Cleaning up",
        done: "Installation complete",
      },
      errors: {
        network: "The release server could not be reached. Check your connection and try again.",
        manifest: "The release manifest is damaged or not meant for this installer.",
        signature: "The release signature could not be verified, so nothing was installed.",
        integrity: "The downloaded package does not match its checksum. It was discarded.",
        decrypt: "The package is encrypted and this installer cannot open it.",
        target: "That install folder cannot be used. Choose another one.",
        permission: "Windows denied access to the install folder.",
        disk: "The installer could not write the files to disk.",
        cancelled: "Installation cancelled.",
        unknown: "Something went wrong. The log has the details.",
        bridge: "The installer's backend did not start. Restart Nebula Installer; if it keeps happening, the log has the details.",
      },
    },
    ru: {
      subtitle: "Minecraft Java Edition 1.8.9 · Forge",
      installFolder: "Папка установки",
      browse: "Выбрать",
      shortcut: "Создать ярлык на рабочем столе",
      install: "Установить",
      cancel: "Отмена",
      cancelling: "Отмена…",
      close: "Закрыть",
      launch: "Запустить Nebula",
      openFolder: "Открыть папку",
      openLogs: "Открыть логи",
      retry: "Повторить",
      reinstall: "Установить снова",
      latest: "Доступно",
      installedVersion: "Версия {v} уже установлена — повторная установка восстановит файлы.",
      notInstalled: "Здесь ещё ничего не установлено.",
      doneTitle: "Nebula Client установлен",
      doneSub: "Версия {v} · файлов: {n} · {size}",
      errorTitle: "Установка не удалась",
      errorCancelled: "Установка отменена.",
      warning: "Завершено с замечаниями: {v}",
      stage: {
        prepare: "Подготовка",
        manifest: "Чтение манифеста релиза",
        download: "Загрузка Nebula Client",
        verify: "Проверка SHA-256",
        decrypt: "Расшифровка пакета",
        extract: "Установка файлов",
        commit: "Завершение установки",
        shortcut: "Создание ярлыка",
        cleanup: "Очистка временных файлов",
        done: "Установка завершена",
      },
      errors: {
        network: "Сервер релизов недоступен. Проверьте подключение и повторите попытку.",
        manifest: "Манифест релиза повреждён или предназначен для другого установщика.",
        signature: "Подпись релиза не подтверждена, поэтому ничего не установлено.",
        integrity: "Контрольная сумма пакета не совпала. Пакет удалён.",
        decrypt: "Пакет зашифрован, и этот установщик не может его открыть.",
        target: "Эту папку установки использовать нельзя. Выберите другую.",
        permission: "Windows запретила доступ к папке установки.",
        disk: "Не удалось записать файлы на диск.",
        cancelled: "Установка отменена.",
        unknown: "Что-то пошло не так. Подробности в логе.",
        bridge: "Внутренний модуль установщика не запустился. Перезапустите Nebula Installer; если ошибка повторяется, подробности в логе.",
      },
    },
  };

  const lang = (navigator.language || "en").toLowerCase().startsWith("ru") ? "ru" : "en";
  const T = I18N[lang] || I18N.en;

  const fmt = (template, values) =>
    template.replace(/\{(\w+)\}/g, (_, key) => (values[key] === undefined ? "" : String(values[key])));

  /* ---------- platform bridge ---------- */

  // Wails injects window.go and window.runtime when the runtime is ready, which
  // can be after this script runs on a slow first paint. Never conclude "not a
  // Wails app" from a single look: wait for the bridge, and fall back to the
  // design mock only where a mock is legitimate (a plain browser).
  let bridge = null;
  let eventsApi = null;
  let isMock = false;

  const MOCK_ALLOWED =
    location.protocol === "file:" || new URLSearchParams(location.search).has("mock");

  async function waitForBridge(timeoutMs) {
    const deadline = Date.now() + timeoutMs;
    for (;;) {
      if (window.go && window.go.main && window.go.main.App) {
        bridge = window.go.main.App;
        eventsApi = window.runtime || null;
        return true;
      }
      if (Date.now() >= deadline) return false;
      await new Promise((resolve) => setTimeout(resolve, 50));
    }
  }

  async function call(method, ...args) {
    if (bridge) return bridge[method](...args);
    if (isMock) return mockCall(method, ...args);
    throw new Error("installer backend is not available");
  }

  /* ---------- state ---------- */

  const state = {
    targetDir: "",
    installed: null,
    canLaunch: false,
    busy: false,
    cancelling: false,
    latest: null,
    shortcut: true,
  };

  const $ = (selector) => document.querySelector(selector);
  const el = {
    screens: document.querySelectorAll("[data-screen]"),
    path: $("#path"),
    hint: $("#hint"),
    shortcut: $("#shortcut"),
    install: $("#btn-install"),
    browse: $("#btn-browse"),
    latest: $("#latest"),
    version: $("#version"),
    percent: $("#percent"),
    stageLabel: $("#stage-label"),
    barFill: $("#bar-fill"),
    metricBytes: $("#metric-bytes"),
    metricSpeed: $("#metric-speed"),
    metricEta: $("#metric-eta"),
    detail: $("#detail"),
    cancel: $("#btn-cancel"),
    doneSub: $("#done-sub"),
    launch: $("#btn-launch"),
    folder: $("#btn-folder"),
    reinstall: $("#btn-reinstall"),
    errorTitle: $("#error-title"),
    errorMessage: $("#error-message"),
    errorDetail: $("#error-detail"),
    retry: $("#btn-retry"),
    logs: $("#btn-logs"),
  };

  /* ---------- rendering ---------- */

  function applyI18n() {
    document.querySelectorAll("[data-i18n]").forEach((node) => {
      const key = node.getAttribute("data-i18n");
      if (T[key]) node.textContent = T[key];
    });
    document.documentElement.lang = lang;
  }

  function showScreen(name) {
    el.screens.forEach((screen) => {
      screen.hidden = screen.getAttribute("data-screen") !== name;
    });
  }

  function renderHint() {
    if (!el.hint) return;
    el.hint.classList.remove("warn");
    if (state.installed && state.installed.version) {
      el.hint.textContent = fmt(T.installedVersion, { v: state.installed.version });
    } else {
      el.hint.textContent = T.notInstalled;
    }
  }

  function renderSetup() {
    if (el.path) el.path.value = state.targetDir || "";
    if (el.version) el.version.textContent = state.installerVersion ? "v" + state.installerVersion : "";
    if (el.latest) {
      el.latest.textContent = state.latest ? `${T.latest} ${state.latest}` : "";
    }
    renderHint();
  }

  function bytes(n) {
    if (!n || n < 0) return "0 B";
    const units = ["B", "KB", "MB", "GB"];
    let value = n;
    let i = 0;
    while (value >= 1024 && i < units.length - 1) {
      value /= 1024;
      i += 1;
    }
    return `${value < 10 && i > 0 ? value.toFixed(1) : Math.round(value)} ${units[i]}`;
  }

  function duration(seconds) {
    if (!seconds || seconds < 0 || !isFinite(seconds)) return "";
    if (seconds < 60) return `${Math.round(seconds)}s`;
    const m = Math.floor(seconds / 60);
    const s = Math.round(seconds % 60);
    return `${m}m ${s}s`;
  }

  function resetProgress() {
    el.percent.textContent = "0%";
    el.stageLabel.textContent = T.stage.prepare;
    el.barFill.style.width = "0%";
    el.metricBytes.textContent = "";
    el.metricSpeed.textContent = "";
    el.metricEta.textContent = "";
    el.detail.textContent = "";
    el.cancel.disabled = false;
    el.cancel.textContent = T.cancel;
  }

  function renderProgress(p) {
    const pct = Math.max(0, Math.min(100, Number(p.percent) || 0));
    el.percent.textContent = `${Math.floor(pct)}%`;
    el.barFill.style.width = `${pct}%`;

    const label = (T.stage && T.stage[p.stage]) || p.message || "";
    el.stageLabel.textContent = label;

    if (p.bytesTotal > 0) {
      el.metricBytes.textContent = `${bytes(p.bytesDone)} / ${bytes(p.bytesTotal)}`;
    } else if (p.bytesDone > 0) {
      el.metricBytes.textContent = bytes(p.bytesDone);
    } else {
      el.metricBytes.textContent = "";
    }

    // Speed and ETA only mean something while bytes are moving.
    if (p.stage === "download" && p.speedBps > 0) {
      el.metricSpeed.textContent = `${bytes(p.speedBps)}/s`;
      el.metricEta.textContent = p.eta > 0 ? duration(p.eta) : "";
    } else {
      el.metricSpeed.textContent = "";
      el.metricEta.textContent = p.stage === "extract" ? bytes(p.bytesDone) : "";
    }

    el.detail.textContent = p.detail || "";
  }

  function showDone(result) {
    state.busy = false;
    state.cancelling = false;
    const warnings = (result && result.warnings) || [];
    if (result && result.version) {
      state.latest = result.version;
    }
    el.doneSub.textContent = fmt(T.doneSub, {
      v: (result && result.version) || "",
      n: (result && result.files) || 0,
      size: bytes((result && result.bytes) || 0),
    });
    el.launch.disabled = !state.canLaunch;
    if (warnings.length) {
      el.doneSub.textContent += ` — ${fmt(T.warning, { v: warnings[0] })}`;
    }
    showScreen("done");
  }

  function showError(payload) {
    state.busy = false;
    state.cancelling = false;
    const code = (payload && payload.code) || "unknown";
    el.errorTitle.textContent = code === "cancelled" ? T.errorCancelled : T.errorTitle;
    el.errorMessage.textContent = code === "cancelled" ? "" : (T.errors && T.errors[code]) || T.errors.unknown;
    el.errorDetail.textContent = code === "cancelled" ? "" : (payload && payload.message) || "";
    el.retry.disabled = false;
    showScreen("error");
  }

  function showBridgeFailure() {
    state.busy = false;
    el.errorTitle.textContent = T.errorTitle;
    el.errorMessage.textContent = T.errors.bridge;
    el.errorDetail.textContent = "window.go is undefined";
    el.retry.disabled = true;
    showScreen("error");
  }

  /* ---------- actions ---------- */

  async function beginInstall() {
    state.shortcut = el.shortcut.checked;
    resetProgress();
    showScreen("progress");
    state.busy = true;
    try {
      await call("Start", { targetDir: el.path.value.trim(), skipShortcut: !state.shortcut });
    } catch (err) {
      showError({ code: "target", message: String(err) });
    }
  }

  async function syncTarget() {
    const value = el.path.value.trim();
    if (!value || value === state.targetDir) return;
    try {
      const next = await call("SetTargetDir", value);
      if (next) {
        state.targetDir = next.targetDir;
        state.installed = next.installed;
        state.canLaunch = next.canLaunch;
        el.path.value = state.targetDir;
        renderHint();
      }
    } catch (err) {
      el.hint.classList.add("warn");
      el.hint.textContent = T.errors.target;
    }
  }

  function wire() {
    el.install.addEventListener("click", beginInstall);
    el.retry.addEventListener("click", () => showScreen("setup"));
    el.reinstall.addEventListener("click", beginInstall);
    el.path.addEventListener("change", syncTarget);
    el.path.addEventListener("blur", syncTarget);

    el.browse.addEventListener("click", async () => {
      try {
        const dir = await call("PickDirectory");
        if (dir) {
          state.targetDir = dir;
          el.path.value = dir;
          const next = await call("Bootstrap");
          if (next) {
            state.installed = next.installed;
            state.canLaunch = next.canLaunch;
          }
          renderHint();
        }
      } catch (err) {
        el.hint.classList.add("warn");
        el.hint.textContent = T.errors.target;
      }
    });

    el.cancel.addEventListener("click", async () => {
      if (state.cancelling) return;
      state.cancelling = true;
      el.cancel.disabled = true;
      el.cancel.textContent = T.cancelling;
      try {
        await call("Cancel");
      } catch (err) {
        /* nothing useful to do: the run will report its own ending */
      }
    });

    el.launch.addEventListener("click", () => call("LaunchClient").catch(() => {}));
    el.folder.addEventListener("click", () => call("OpenInstallDir").catch(() => {}));
    el.logs.addEventListener("click", () => call("OpenLogFolder").catch(() => {}));
    $("#btn-close-done").addEventListener("click", () => call("QuitApp"));
    $("#btn-close-error").addEventListener("click", () => call("QuitApp"));
    $("#btn-close").addEventListener("click", () => call("QuitApp"));
    $("#btn-min").addEventListener("click", () => call("Minimise"));
  }

  function subscribe() {
    if (!eventsApi || !eventsApi.EventsOn) return;
    eventsApi.EventsOn("install:progress", renderProgress);
    eventsApi.EventsOn("install:cancelled", () => showError({ code: "cancelled", message: "" }));
    eventsApi.EventsOn("install:error", showError);
    eventsApi.EventsOn("install:done", (result) => {
      state.canLaunch = true;
      showDone(result);
    });
    eventsApi.EventsOn("install:state", (next) => {
      if (!next) return;
      state.busy = !!next.busy;
      state.installed = next.installed;
      state.canLaunch = !!next.canLaunch;
      if (!state.busy) return;
      showScreen("progress");
    });
  }

  async function boot() {
    applyI18n();
    wire();

    if (!(await waitForBridge(4000))) {
      if (!MOCK_ALLOWED) {
        showBridgeFailure();
        return;
      }
      // A plain browser for design review: no bridge will ever appear, so route
      // "runtime" events into the same handlers the real app uses.
      isMock = true;
      eventsApi = {
        EventsOn: (name, cb) => {
          (mockListeners[name] = mockListeners[name] || []).push(cb);
        },
      };
      console.info("[nebula] Wails runtime not found — running the design mock.");
    }

    subscribe();

    try {
      const initial = await call("Bootstrap");
      if (initial) {
        state.targetDir = initial.targetDir || "";
        state.installed = initial.installed || null;
        state.canLaunch = !!initial.canLaunch;
        state.busy = !!initial.busy;
        state.installerVersion = initial.installerVersion || "";
      }
    } catch (err) {
      console.warn("[nebula] bootstrap failed", err);
    }

    renderSetup();
    if (state.busy) {
      resetProgress();
      showScreen("progress");
    } else {
      showScreen("setup");
    }

    // Best effort: show which version is published. A failure here is not an
    // error the user needs to see, because installing reports it properly.
    call("CheckLatest")
      .then((release) => {
        if (release && release.version) {
          state.latest = release.version;
          if (el.latest) el.latest.textContent = `${T.latest} ${release.version}`;
        }
      })
      .catch(() => {});
  }

  /* ---------- design mock ---------- */

  const mock = {
    dir: "C:\\Users\\you\\AppData\\Local\\Nebula\\Client",
    installed: null,
    timer: null,
  };

  function mockCall(method, ...args) {
    switch (method) {
      case "Bootstrap":
        return Promise.resolve({
          installerVersion: "1.0.0",
          productName: "Nebula Client",
          manifestUrl: "https://releases.example/manifest.json",
          targetDir: mock.dir,
          installed: mock.installed,
          busy: false,
          canLaunch: !!mock.installed,
          platform: "windows/amd64",
          devMode: true,
        });
      case "CheckLatest":
        return Promise.resolve({ version: "1.0.0" });
      case "SetTargetDir":
        mock.dir = args[0] || mock.dir;
        return Promise.resolve({ targetDir: mock.dir, installed: mock.installed, canLaunch: !!mock.installed });
      case "PickDirectory":
        return Promise.resolve(mock.dir);
      case "Start":
        return mockStart();
      case "Cancel":
        clearInterval(mock.timer);
        mock.timer = null;
        emit("install:cancelled", null);
        return Promise.resolve();
      case "LaunchClient":
      case "OpenInstallDir":
      case "OpenLogFolder":
      case "QuitApp":
      case "Minimise":
        return Promise.resolve();
      default:
        return Promise.resolve(null);
    }
  }

  function emit(name, payload) {
    const listeners = mockListeners[name] || [];
    listeners.forEach((fn) => fn(payload));
  }

  const mockListeners = {};

  function mockStart() {
    const stages = [
      ["manifest", 4],
      ["download", 72],
      ["verify", 80],
      ["extract", 96],
      ["commit", 99],
      ["cleanup", 100],
    ];
    let pct = 0;
    clearInterval(mock.timer);
    mock.timer = setInterval(() => {
      pct = Math.min(100, pct + Math.random() * 6 + 1);
      let stage = "download";
      for (const [name, limit] of stages) {
        if (pct <= limit) {
          stage = name;
          break;
        }
      }
      emit("install:progress", {
        stage,
        percent: pct,
        message: "",
        detail: stage === "extract" ? "mods/nebula-hud-1.0.jar" : "",
        bytesDone: Math.round((pct / 100) * 268435456),
        bytesTotal: 268435456,
        speedBps: 9.4 * 1024 * 1024,
        eta: Math.round((100 - pct) / 6),
      });
      if (pct >= 100) {
        clearInterval(mock.timer);
        mock.timer = null;
        mock.installed = { version: "1.0.0" };
        emit("install:done", { version: "1.0.0", files: 1284, bytes: 402653184, warnings: [] });
      }
    }, 180);
    return Promise.resolve({});
  }

  boot();
})();

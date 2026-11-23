/* Nebula Installer UI.
 *
 * Three screens: welcome, settings, installation. Everything happens through the
 * Wails bindings (window.go.main.App.*) and the events the Go side emits:
 * install:progress, install:done, install:error, install:cancelled, install:state.
 *
 * The progress bar only ever shows what the backend reports. It is clamped to be
 * monotonic, never animated on a timer: an install that has not moved really has
 * not moved.
 */
(() => {
  "use strict";

  /* ---------- strings ---------- */

  const I18N = {
    ru: {
      next: "Далее",
      installPath: "Путь установки",
      browse: "Обзор",
      createShortcut: "Создать ярлык",
      startInstall: "Начать установку",
      cancel: "Отмена",
      cancelling: "Отмена…",
      close: "Закрыть",
      logs: "Логи",
      back: "Назад",
      done: "Готово",
      play: "Играть",
      welcomeLead:
        "Установит Nebula Launcher: Java 8, Minecraft 1.8.9 и клиент лаунчер подготовит сам.",
      installed: "Уже установлено: {v}. Установка обновит файлы.",
      target: "Эту папку нельзя использовать для установки.",
      errors: {
        network: "Не удалось связаться с сервером релизов. Проверьте подключение.",
        manifest: "Манифест релиза повреждён или не подходит этому установщику.",
        signature: "Подпись релиза не подтверждена. Установка остановлена.",
        integrity: "Контрольная сумма пакета не совпала. Пакет удалён.",
        decrypt: "Не удалось расшифровать пакет.",
        target: "Эту папку нельзя использовать для установки.",
        permission: "Windows запретила доступ к папке установки.",
        disk: "Не удалось записать файлы на диск.",
        cancelled: "Установка отменена.",
        bridge: "Внутренний модуль установщика не запустился. Перезапустите установщик.",
        unknown: "Установка не завершена. Подробности в логе.",
      },
    },
    en: {
      next: "Next",
      installPath: "Install folder",
      browse: "Browse",
      createShortcut: "Create a desktop shortcut",
      startInstall: "Start installation",
      cancel: "Cancel",
      cancelling: "Cancelling…",
      close: "Close",
      logs: "Logs",
      back: "Back",
      done: "Done",
      play: "Play",
      welcomeLead:
        "Installs Nebula Launcher. The launcher provides Java 8, Minecraft 1.8.9 and the client itself.",
      installed: "Version {v} is already installed. Installing again updates the files.",
      target: "That folder cannot be used for the installation.",
      errors: {
        network: "The release server could not be reached. Check your connection.",
        manifest: "The release manifest is damaged or not meant for this installer.",
        signature: "The release signature could not be verified. Nothing was installed.",
        integrity: "The downloaded package does not match its checksum. It was discarded.",
        decrypt: "The package could not be decrypted.",
        target: "That folder cannot be used for the installation.",
        permission: "Windows denied access to the install folder.",
        disk: "The installer could not write the files to disk.",
        cancelled: "Installation cancelled.",
        bridge: "The installer's backend did not start. Restart the installer.",
        unknown: "The installation did not finish. The log has the details.",
      },
    },
  };

  const lang = (navigator.language || "ru").toLowerCase().startsWith("en") ? "en" : "ru";
  const T = I18N[lang];
  const fmt = (tpl, values) =>
    tpl.replace(/\{(\w+)\}/g, (_, key) => (values[key] === undefined ? "" : String(values[key])));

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

  // The stage names the backend reports, in the interface language. The backend
  // sends its own English label as p.message; this only translates it when the
  // stage is one we know, so an unknown stage still shows something real.
  const STAGES = {
    ru: {
      prepare: "Подготовка",
      manifest: "Чтение манифеста",
      download: "Загрузка Nebula Launcher",
      verify: "Проверка SHA-256",
      decrypt: "Расшифровка пакета",
      extract: "Установка файлов",
      commit: "Завершение установки",
      shortcut: "Создание ярлыка",
      cleanup: "Очистка",
      done: "Установка завершена",
    },
    en: {},
  };

  const state = {
    screen: "boot",
    target: "",
    installed: null,
    busy: false,
    canLaunch: false,
    percent: 0,
  };

  const $ = (selector) => document.querySelector(selector);
  const el = {
    body: document.body,
    screens: document.querySelectorAll(".screen[data-screen]"),
    path: $("#path"),
    hint: $("#hint"),
    shortcut: $("#shortcut"),
    next: $("#to-settings"),
    browse: $("#browse"),
    start: $("#start"),
    bar: $("#bar"),
    percent: $("#percent"),
    stage: $("#stage"),
    cancel: $("#cancel"),
    launch: $("#launch"),
    doneDetail: $("#done-detail"),
    doneLogs: $("#open-logs-done"),
    errorText: $("#error-text"),
    errorDetail: $("#error-detail"),
    retry: $("#retry"),
    logs: $("#open-logs"),
  };

  /* ---------- rendering ---------- */

  function applyI18n() {
    document.querySelectorAll("[data-i18n]").forEach((node) => {
      const key = node.getAttribute("data-i18n");
      if (T[key]) node.textContent = T[key];
    });
    document.documentElement.lang = lang;
  }

  function show(name) {
    state.screen = name;
    el.body.dataset.screen = name;
    el.screens.forEach((screen) => {
      screen.hidden = screen.getAttribute("data-screen") !== name;
    });
  }

  function renderHint(message, warn) {
    el.hint.textContent = message || "";
    el.hint.title = warn ? el.hint.textContent : "";
    el.hint.classList.toggle("warn", !!warn);
  }

  function renderInstalled() {
    if (state.installed && state.installed.version) {
      renderHint(fmt(T.installed, { v: state.installed.version }), false);
      return;
    }
    renderHint("", false);
  }

  function resetProgress() {
    state.percent = 0;
    el.bar.style.width = "0%";
    el.bar.classList.remove("moving");
    el.percent.textContent = "0%";
    el.stage.textContent = "";
  }

  // Real progress only, and never backwards: the backend already reports a
  // monotonic percentage, and this keeps a late or repeated event from moving the
  // bar back. The highlight follows the bar, so an install that has not started
  // moving does not look busy.
  function renderProgress(p) {
    const incoming = Number(p && p.percent);
    if (Number.isFinite(incoming) && incoming > state.percent) {
      state.percent = Math.min(100, incoming);
    }
    el.bar.style.width = state.percent + "%";
    el.bar.classList.toggle("moving", state.percent > 0);
    el.percent.textContent = Math.floor(state.percent) + "%";
    if (p && p.stage) {
      const labels = STAGES[lang] || {};
      el.stage.textContent = labels[p.stage] || p.message || "";
    }
  }

  // Play only exists when the backend has confirmed a launcher it can start:
  // offering to run something that is not there is worse than hiding the button.
  function updateDoneActions() {
    if (el.launch) el.launch.hidden = !state.canLaunch;
  }

  function showDone(res) {
    state.busy = false;
    state.percent = 100;
    el.bar.style.width = "100%";
    el.percent.textContent = "100%";
    el.bar.classList.remove("moving");
    el.stage.textContent = "";
    if (el.doneDetail) {
      el.doneDetail.textContent = res && res.version ? "v" + res.version : "";
    }
    updateDoneActions();
    show("done");
  }

  function showError(payload) {
    const code = (payload && payload.code) || "unknown";
    state.busy = false;
    el.bar.style.width = "0%";
    el.percent.textContent = "0%";
    el.cancel.disabled = false;
    el.cancel.textContent = T.cancel;
    el.errorText.textContent = (T.errors && T.errors[code]) || T.errors.unknown;
    el.errorDetail.textContent = (payload && payload.message) || "";
    show("error");
  }

  /* ---------- actions ---------- */

  // Resolves the folder, creates it when missing and proves it is writable
  // before anything is downloaded. Errors stay on the settings screen.
  async function preflight() {
    el.path.classList.remove("invalid");
    renderHint("", false);
    try {
      const report = await call("CheckTarget", el.path.value.trim());
      state.target = report.path;
      state.installed = report.installed || null;
      el.path.value = report.path;
      renderInstalled();
      return report;
    } catch (err) {
      el.path.classList.add("invalid");
      renderHint(T.target, true);
      el.hint.title = String(err);
      return null;
    }
  }

  async function syncTarget() {
    const value = el.path.value.trim();
    if (!value) return;
    try {
      const next = await call("SetTargetDir", value);
      if (next) {
        state.target = next.targetDir || value;
        state.installed = next.installed || null;
        el.path.value = state.target;
        el.path.classList.remove("invalid");
        renderInstalled();
      }
    } catch (err) {
      el.path.classList.add("invalid");
      renderHint(T.target, true);
      el.hint.title = String(err);
    }
  }

  async function startInstall() {
    if (state.busy) return;
    state.busy = true;
    el.start.disabled = true;

    const report = await preflight();
    if (!report) {
      state.busy = false;
      el.start.disabled = false;
      el.path.focus();
      return;
    }

    resetProgress();
    el.cancel.disabled = false;
    el.cancel.textContent = T.cancel;
    show("install");

    try {
      // Start returns as soon as the work is running in Go; everything else
      // arrives as events.
      await call("Start", { targetDir: report.path, skipShortcut: !el.shortcut.checked });
    } catch (err) {
      showError({ code: "target", message: String(err) });
    } finally {
      el.start.disabled = false;
    }
  }

  async function cancelInstall() {
    if (!state.busy || el.cancel.disabled) return;
    el.cancel.disabled = true;
    el.cancel.textContent = T.cancelling;
    try {
      await call("Cancel");
    } catch (err) {
      // The run reports its own ending; nothing useful to do here.
    }
  }

  function backToSettings() {
    show("settings");
    renderInstalled();
  }

  /* ---------- wiring ---------- */

  function wire() {
    el.next.addEventListener("click", () => {
      show("settings");
      renderInstalled();
    });

    el.browse.addEventListener("click", async () => {
      try {
        const dir = await call("PickDirectory");
        if (!dir) return;
        el.path.value = dir;
        state.target = dir;
        await preflight();
      } catch (err) {
        el.path.classList.add("invalid");
        renderHint(T.target, true);
        el.hint.title = String(err);
      }
    });

    el.path.addEventListener("change", syncTarget);
    el.path.addEventListener("blur", syncTarget);
    el.start.addEventListener("click", startInstall);
    el.cancel.addEventListener("click", cancelInstall);
    el.retry.addEventListener("click", backToSettings);
    el.logs.addEventListener("click", () => call("OpenLogFolder").catch(() => {}));
    if (el.doneLogs) el.doneLogs.addEventListener("click", () => call("OpenLogFolder").catch(() => {}));
    if (el.launch) {
      el.launch.addEventListener("click", () => {
        // LaunchClient starts the installed launcher detached and returns; the
        // installer has nothing left to do, so it closes once that succeeded.
        el.launch.disabled = true;
        call("LaunchClient")
          .then(() => call("QuitApp"))
          .catch((err) => {
            el.launch.disabled = false;
            showError({ code: "unknown", message: String(err) });
          });
      });
    }
    $("#close-done").addEventListener("click", () => call("QuitApp"));
    $("#close-error").addEventListener("click", () => call("QuitApp"));
    $("#btn-close").addEventListener("click", () => call("QuitApp"));
    $("#btn-min").addEventListener("click", () => call("Minimise"));
  }

  function subscribe() {
    if (!eventsApi || !eventsApi.EventsOn) return;

    eventsApi.EventsOn("install:progress", renderProgress);
    eventsApi.EventsOn("install:done", showDone);
    eventsApi.EventsOn("install:error", showError);
    eventsApi.EventsOn("install:cancelled", () => {
      state.busy = false;
      backToSettings();
    });
    eventsApi.EventsOn("install:state", (next) => {
      if (!next) return;
      state.installed = next.installed || null;
      state.canLaunch = !!next.canLaunch;
      updateDoneActions();
      if (next.targetDir) {
        state.target = next.targetDir;
        if (!el.path.value) el.path.value = next.targetDir;
      }
      // A reload in the middle of an installation lands back on that screen.
      if (next.busy && state.screen !== "install") {
        state.busy = true;
        resetProgress();
        show("install");
      }
    });
  }

  // The logo is frontend/dist/logo.svg, the project's own mark. The fallback below
  // stays for a build where the file is missing: the window must never render a
  // broken image, and it must never show a letter in place of the mark.
  function ensureLogoFallback() {
    document.querySelectorAll("img.logo").forEach((img) => {
      const fallback = () => {
        if (img.dataset.fallbackApplied) return;
        img.dataset.fallbackApplied = "1";
        img.src = "logo.svg";
      };
      if (img.complete && img.naturalWidth === 0) {
        fallback();
        return;
      }
      img.addEventListener("error", fallback, { once: true });
    });
  }

  async function boot() {
    const startedAt = Date.now();
    applyI18n();
    ensureLogoFallback();
    wire();

    if (!(await waitForBridge(4000))) {
      if (!MOCK_ALLOWED) {
        showError({ code: "bridge", message: "window.go is undefined" });
        return;
      }
      // A plain browser for design review: no bridge will ever appear.
      isMock = true;
      eventsApi = {
        EventsOn: (name, cb) => {
          (mockListeners[name] = mockListeners[name] || []).push(cb);
        },
      };
    }

    subscribe();

    try {
      const initial = await call("Bootstrap");
      if (initial) {
        state.target = initial.targetDir || "";
        state.installed = initial.installed || null;
        state.busy = !!initial.busy;
        state.canLaunch = !!initial.canLaunch;
        el.path.value = state.target;
        updateDoneActions();
      }
    } catch (err) {
      console.warn("[nebula] bootstrap failed", err);
    }

    // Hold the mark for a moment so a fast start does not flash through the
    // splash, then hand over to the first real screen. Nothing here implies
    // progress: the splash only says the window is alive.
    const remaining = Math.max(0, 320 - (Date.now() - startedAt));
    if (remaining > 0) await new Promise((resolve) => setTimeout(resolve, remaining));

    if (state.busy) {
      resetProgress();
      show("install");
      return;
    }
    updateDoneActions();
    show("welcome");
  }

  /* ---------- design mock ---------- */

  const mock = {
    dir: "C:\\Users\\you\\AppData\\Local\\Nebula\\Client",
    installed: null,
    timer: null,
  };

  const mockListeners = {};

  function emit(name, payload) {
    (mockListeners[name] || []).forEach((fn) => fn(payload));
  }

  function mockCall(method, ...args) {
    switch (method) {
      case "Bootstrap":
        return Promise.resolve({ targetDir: mock.dir, installed: mock.installed, busy: false });
      case "CheckTarget":
        mock.dir = (args[0] || "").trim() || mock.dir;
        return Promise.resolve({ path: mock.dir, existed: true, writable: true, installed: mock.installed });
      case "SetTargetDir":
        mock.dir = args[0] || mock.dir;
        return Promise.resolve({ targetDir: mock.dir, installed: mock.installed });
      case "PickDirectory":
        return Promise.resolve(mock.dir);
      case "OpenLogFolder":
        return Promise.resolve(null);
      case "Start":
        return mockStart();
      case "Cancel":
        clearInterval(mock.timer);
        mock.timer = null;
        emit("install:cancelled", null);
        return Promise.resolve();
      default:
        return Promise.resolve(null);
    }
  }

  function mockStart() {
    let pct = 0;
    clearInterval(mock.timer);
    mock.timer = setInterval(() => {
      pct = Math.min(100, pct + Math.random() * 7 + 2);
      emit("install:progress", {
        stage: "download",
        percent: pct,
        message: "",
        detail: "",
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
    }, 160);
    return Promise.resolve({});
  }

  boot();
})();

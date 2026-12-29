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
      next: "Настроить установку",
      settings: "Параметры установки",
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
      manage: "Установка",
      manageTitle: "Обслуживание установки",
      detected: "Найдена установка {v}",
      detectedNone: "Установка не найдена.",
      installVersion: "версия {v}",
      noRecord: "файлы на месте, записи нет",
      notInstalled: "не установлено",
      diagnostics: "Диагностика",
      repair: "Восстановить",
      remove: "Удалить Nebula",
      removeConfirm: "Удалить",
      removeWarning:
        "Файлы, ярлыки и запись в «Приложениях» будут удалены. Действие необратимо.",
      keepSettings: "Сохранить файлы установки",
      repaired: "Восстановлено: {v}",
      healthy: "Проблем не найдено.",
      problems: "Проблем: {n}",
      checking: "Проверяем…",
      repairing: "Восстановление…",
      removeProgress: "Удаляем…",
      removeDone: "Удалено: {dir}",
      removeKeep: "Файлы сохранены, ярлыки и запись удалены.",
      pathLabel: "Папка",
      launcher: "Лаунчер",
      files: "Файлы",
      freeSpace: "Свободно",
      updateInstaller: "Обновить установщик",
      updateApply: "Скачать и запустить",
      upToDate: "Установщик последней версии: {v}.",
      updateAvailable: "Доступен установщик {v}, сейчас {cur}.",
      updateStarted: "Новый установщик запущен: {p}",
      downloading: "Загружаем…",
      verify: "Проверка",
      verifyTitle: "Проверка сборки",
      verifyAll: "Проверить всё",
      verifyStop: "Остановить",
      verifyFolder: "Папка…",
      verifyScript: "Скрипт",
      verifyChecking: "Запуск…",
      verifyNotRun: "не запускалось",
      verifyRunningChip: "идёт",
      verifyPassed: "пройдено",
      verifyFailed: "не пройдено",
      verifySkipped: "пропущено",
      verifyStoppedChip: "остановлено",
      verifyUnfinished: "не завершено",
      verifyWillSkip: "будет пропущено: {r}",
      verifyRunStep: "Запустить шаг",
      verifyMissing: "Проверочный скрипт не найден.",
      verifyDone: "Пройдено {p}, не пройдено {f}, пропущено {s}.",
      verifyStopped: "Проверка остановлена: шаг, который шёл, не завершён.",
      verifyNotStarted: "Проверка не запустилась: {e}",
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
      next: "Set up installation",
      settings: "Installation options",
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
      manage: "Installation",
      manageTitle: "Maintain the installation",
      detected: "Found version {v}",
      detectedNone: "Nebula is not installed.",
      installVersion: "version {v}",
      noRecord: "files present, no record",
      notInstalled: "not installed",
      diagnostics: "Diagnostics",
      repair: "Repair",
      remove: "Remove Nebula",
      removeConfirm: "Remove",
      removeWarning:
        "The files, the shortcuts and the Apps & features entry will be deleted. This cannot be undone.",
      keepSettings: "Keep the installation files",
      repaired: "Repaired: {v}",
      healthy: "No problems found.",
      problems: "Problems: {n}",
      checking: "Checking…",
      repairing: "Repairing…",
      removeProgress: "Removing…",
      removeDone: "Removed: {dir}",
      removeKeep: "The files were kept; shortcuts and the entry were removed.",
      pathLabel: "Folder",
      launcher: "Launcher",
      files: "Files",
      freeSpace: "Free",
      updateInstaller: "Update the installer",
      updateApply: "Download and start",
      upToDate: "The installer is up to date ({v}).",
      updateAvailable: "Installer {v} is published, this is {cur}.",
      updateStarted: "The new installer was started: {p}",
      downloading: "Downloading…",
      verify: "Verification",
      verifyTitle: "Verify the build",
      verifyAll: "Verify everything",
      verifyStop: "Stop",
      verifyFolder: "Folder…",
      verifyScript: "Script",
      verifyChecking: "Starting…",
      verifyNotRun: "not run",
      verifyRunningChip: "running",
      verifyPassed: "passed",
      verifyFailed: "failed",
      verifySkipped: "skipped",
      verifyStoppedChip: "stopped",
      verifyUnfinished: "unfinished",
      verifyWillSkip: "will be skipped: {r}",
      verifyRunStep: "Run this step",
      verifyMissing: "The verification script was not found.",
      verifyDone: "Passed {p}, failed {f}, skipped {s}.",
      verifyStopped: "Verification stopped: the step that was running did not finish.",
      verifyNotStarted: "The verification did not start: {e}",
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
    repairing: false,
    health: null,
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
    toManage: $("#to-manage"),
    manageSummary: $("#manage-summary"),
    detectList: $("#detect-list"),
    manageStatus: $("#manage-status"),
    manageBack: $("#manage-back"),
    manageClose: $("#manage-close"),
    btnDiagnostics: $("#btn-diagnostics"),
    btnRepair: $("#btn-repair"),
    btnRemove: $("#btn-remove"),
    btnUpdate: $("#btn-update"),
    updateStatus: $("#update-status"),
    updateApply: $("#update-apply"),
    removeConfirm: $("#remove-confirm"),
    removeWarning: $("#remove-warning"),
    removeYes: $("#remove-yes"),
    removeNo: $("#remove-no"),
    keepSettings: $("#keep-settings"),
    diagSummary: $("#diag-summary"),
    diagList: $("#diag-list"),
    diagBack: $("#diag-back"),
    diagLogs: $("#diag-logs"),
    toVerify: $("#to-verify"),
    btnVerify: $("#btn-verify"),
    verifySummary: $("#verify-summary"),
    verifyCommand: $("#verify-command"),
    verifyStatus: $("#verify-status"),
    verifyList: $("#verify-list"),
    verifyOutput: $("#verify-output"),
    verifyAll: $("#verify-all"),
    verifyStop: $("#verify-stop"),
    verifyFolder: $("#verify-folder"),
    verifyScript: $("#verify-script"),
    verifyLogs: $("#verify-logs"),
    verifyBack: $("#verify-back"),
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
    el.bar.style.width = "100%";
    el.bar.style.transform = "scaleX(0)";
    el.percent.textContent = "0%";
    el.stage.textContent = T.checking;
    $("#transfer").textContent = "";
  }

  function renderProgress(p) {
    if (!p || state.screen !== "install") return;
    const incoming = Number(p.percent);
    if (Number.isFinite(incoming) && incoming > state.percent) {
      state.percent = Math.min(100, incoming);
    }
    el.bar.style.transform = `scaleX(${state.percent / 100})`;
    const speed = p.speedBps > 0 ? `   ${formatBytes(p.speedBps)}/s` : "";
    $("#transfer").textContent = p.stage === "download" && p.bytesTotal > 0
      ? `${formatBytes(p.bytesDone) || '0 B'} / ${formatBytes(p.bytesTotal)}${speed}` : "";
    if (["commit", "shortcut", "cleanup", "done"].includes(p.stage)) el.cancel.disabled = true;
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
      el.doneDetail.textContent = res && res.repaired
        ? fmt(T.repaired, { v: res.version })
        : res && res.version
          ? "v" + res.version
          : "";
    }
    state.repairing = false;
    if (res && res.version) state.installed = { version: res.version };
    updateDoneActions();
    if (res?.warnings?.length) el.doneDetail.textContent += " — " + res.warnings.join("; ");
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

  /* ---------- maintenance ---------- */

  // Everything below calls a real backend method. Nothing is drawn as a button
  // that has no handler, and no state is invented: the detected folders, the
  // health report and the removal result all come from Go.

  function setManageStatus(text, warn) {
    if (!el.manageStatus) return;
    el.manageStatus.textContent = text || "";
    el.manageStatus.classList.toggle("warn", !!warn);
  }

  function formatBytes(n) {
    const value = Number(n);
    if (!Number.isFinite(value) || value <= 0) return "";
    const units = ["B", "KB", "MB", "GB", "TB"];
    let i = 0;
    let v = value;
    while (v >= 1024 && i < units.length - 1) {
      v /= 1024;
      i += 1;
    }
    return (i === 0 ? String(v) : v.toFixed(1)) + " " + units[i];
  }

  function renderCandidates(candidates) {
    if (!el.detectList) return;
    el.detectList.textContent = "";
    (candidates || []).forEach((candidate) => {
      const item = document.createElement("div");
      item.className = "list-item" + (candidate.entrypointPresent ? " usable" : "");
      const path = document.createElement("span");
      path.className = "item-path";
      path.textContent = candidate.path;
      const meta = document.createElement("span");
      meta.className = "item-meta";
      if (candidate.installed && candidate.installed.version) {
        meta.textContent = fmt(T.installVersion, { v: candidate.installed.version });
      } else {
        meta.textContent = candidate.entrypointPresent ? T.noRecord : T.notInstalled;
      }
      item.append(path, meta);
      el.detectList.append(item);
    });
  }

  function renderManageSummary() {
    const installed = state.installed;
    if (el.manageSummary) {
      el.manageSummary.textContent =
        installed && installed.version
          ? fmt(T.detected, { v: installed.version })
          : T.detectedNone;
      el.manageSummary.title = state.target || "";
    }
    const present = !!(state.health && state.health.exists);
    if (el.btnDiagnostics) el.btnDiagnostics.disabled = !present;
    if (el.btnRepair) el.btnRepair.disabled = !present;
    if (el.btnRemove) el.btnRemove.disabled = !present;
  }

  // Detection asks the backend which folders look like an installation, then
  // inspects the one it would use. A machine with nothing installed is a normal
  // answer, not an error.
  async function refreshManage() {
    setManageStatus(T.checking);
    el.updateApply && (el.updateApply.hidden = true);
    if (el.removeConfirm) el.removeConfirm.hidden = true;
    try {
      const candidates = await call("DetectExisting");
      renderCandidates(candidates);
      const usable = (candidates || []).find((candidate) => candidate.entrypointPresent);
      if (usable) {
        state.target = usable.path;
        state.installed = usable.installed || state.installed;
        try {
          await call("SetTargetDir", usable.path);
        } catch (err) {
          // The inspection below reports what is wrong with the folder.
        }
      }
      state.health = await call("Health").catch(() => null);
      if (!state.installed && state.health && state.health.installed) {
        state.installed = state.health.installed;
      }
      if (!state.target && state.health) state.target = state.health.path || "";
      renderManageSummary();
      setManageStatus("");
      return { candidates, health: state.health };
    } catch (err) {
      renderManageSummary();
      setManageStatus(String(err), true);
      return null;
    }
  }

  async function openDiagnostics() {
    show("diagnostics");
    el.diagList.textContent = "";
    el.diagSummary.textContent = T.checking;
    try {
      const health = await call("Health");
      state.health = health;
      const problems = (health && health.problems) || [];
      el.diagSummary.textContent = problems.length
        ? fmt(T.problems, { n: problems.length })
        : T.healthy;
      problems.forEach((problem) => {
        const item = document.createElement("li");
        item.className = "problem";
        item.textContent = problem;
        el.diagList.append(item);
      });
      const facts = [
        [T.pathLabel, health && health.path],
        [T.installVersion, health && health.installed && health.installed.version],
        [T.launcher, health && health.entrypoint],
        [T.files, health && health.filesOnDisk + " / " + health.filesRecorded],
        [T.freeSpace, health && formatBytes(health.freeBytes)],
      ];
      facts.forEach((pair) => {
        if (!pair[1]) return;
        const item = document.createElement("li");
        item.className = "fact";
        item.textContent = pair[0] + ": " + pair[1];
        el.diagList.append(item);
      });
    } catch (err) {
      el.diagSummary.textContent = String(err);
    }
  }

  // Repair is the installation run with the repair flag: the same events, the
  // same progress bar, the same cancel button.
  async function startRepair() {
    if (state.busy) return;
    state.busy = true;
    state.repairing = true;
    resetProgress();
    el.cancel.disabled = false;
    el.cancel.textContent = T.cancel;
    el.stage.textContent = T.repairing;
    show("install");
    try {
      await call("Start", {
        targetDir: state.target,
        repair: true,
        skipShortcut: !el.shortcut.checked,
      });
    } catch (err) {
      state.repairing = false;
      showError({ code: "target", message: String(err) });
    }
  }

  async function runUninstall() {
    if (state.busy) return;
    state.busy = true;
    if (el.removeYes) el.removeYes.disabled = true;
    setManageStatus(T.removeProgress);
    try {
      const keepFiles = !!(el.keepSettings && el.keepSettings.checked);
      const result = await call("Uninstall", keepFiles);
      state.installed = null;
      state.health = null;
      if (el.removeConfirm) el.removeConfirm.hidden = true;
      const done = result && result.filesRemoved;
      setManageStatus(done ? fmt(T.removeDone, { dir: result.dir }) : T.removeKeep);
      await refreshManage();
    } catch (err) {
      setManageStatus(String(err), true);
    } finally {
      state.busy = false;
      if (el.removeYes) el.removeYes.disabled = false;
    }
  }

  async function checkInstallerUpdate() {
    if (el.updateApply) el.updateApply.hidden = true;
    if (el.updateStatus) el.updateStatus.textContent = "";
    setManageStatus(T.checking);
    try {
      const update = await call("CheckInstallerUpdate");
      if (!update) {
        setManageStatus(T.errors.unknown, true);
        return;
      }
      if (update.available) {
        el.updateStatus.textContent = fmt(T.updateAvailable, {
          v: update.latest,
          cur: update.current,
        });
        el.updateApply.hidden = false;
      } else {
        el.updateStatus.textContent = fmt(T.upToDate, { v: update.current });
      }
      setManageStatus("");
    } catch (err) {
      setManageStatus(String(err), true);
    }
  }

  async function applyInstallerUpdate() {
    if (el.updateApply) el.updateApply.disabled = true;
    setManageStatus(T.downloading);
    try {
      const path = await call("ApplyInstallerUpdate");
      setManageStatus(fmt(T.updateStarted, { p: path }));
      if (el.updateApply) el.updateApply.hidden = true;
    } catch (err) {
      setManageStatus(String(err), true);
    } finally {
      if (el.updateApply) el.updateApply.disabled = false;
    }
  }

  /* ---------- verification ---------- */

  // The checks are the repository's own script. The window never decides what a
  // step did: the chips are written by verify:step and verify:done, which the
  // backend reads from the script's PASS, FAIL and SKIP markers. A step that
  // did not run stays unverified and is never drawn as passed.
  const verifyState = {
    setup: null,
    plan: null,
    running: false,
    from: "welcome",
    lines: 0,
  };

  // The output pane keeps the last lines only: a test run can print thousands,
  // and the window needs to show where a failure happened, not all of it.
  const VERIFY_MAX_LINES = 400;

  function renderVerifySetup() {
    const setup = verifyState.setup;
    if (!setup) return;
    if (!setup.found) {
      el.verifySummary.textContent = T.verifyMissing;
      el.verifySummary.title = setup.reason || "";
      el.verifySummary.classList.add("warn");
      el.verifyCommand.textContent = setup.reason || "";
      el.verifyCommand.title = setup.reason || "";
      return;
    }
    el.verifySummary.textContent = setup.root;
    el.verifySummary.title = setup.script;
    el.verifySummary.classList.remove("warn");
    el.verifyCommand.textContent = setup.command;
    el.verifyCommand.title = setup.command;
  }

  function setVerifyStatus(text, warn) {
    if (!el.verifyStatus) return;
    el.verifyStatus.textContent = text || "";
    el.verifyStatus.classList.toggle("warn", !!warn);
  }

  function setVerifyButtons() {
    const found = !!(verifyState.setup && verifyState.setup.found);
    if (el.verifyAll) el.verifyAll.disabled = !found || verifyState.running;
    if (el.verifyStop) {
      el.verifyStop.hidden = !verifyState.running;
      el.verifyStop.disabled = !verifyState.running;
    }
    if (el.verifyFolder) el.verifyFolder.disabled = verifyState.running;
    if (el.verifyScript) el.verifyScript.disabled = !found;
    document.querySelectorAll("#verify-list .run-step").forEach((button) => {
      const row = button.closest(".verify-item");
      button.disabled = verifyState.running || !row || row.dataset.available !== "1";
    });
  }

  function stepRow(id) {
    if (!el.verifyList) return null;
    for (const row of el.verifyList.children) {
      if (row.dataset.step === id) return row;
    }
    return null;
  }

  // chipFor is the whole vocabulary of a chip: a status that is none of the
  // script's own stays "not run", never a pass.
  function chipFor(status) {
    switch (status) {
      case "running":
        return { text: T.verifyRunningChip, className: "running" };
      case "passed":
        return { text: T.verifyPassed, className: "passed" };
      case "failed":
        return { text: T.verifyFailed, className: "failed" };
      case "stopped":
        return { text: T.verifyStoppedChip, className: "failed" };
      case "unfinished":
        return { text: T.verifyUnfinished, className: "failed" };
      case "skipped":
        return { text: T.verifySkipped, className: "" };
      default:
        return { text: T.verifyNotRun, className: "" };
    }
  }

  function markStep(step) {
    if (!step || !step.id) return;
    const row = stepRow(step.id);
    if (!row) return;
    const chip = row.querySelector(".step-chip");
    if (!chip) return;
    const look = chipFor(step.status);
    chip.textContent = look.text;
    chip.className = "step-chip" + (look.className ? " " + look.className : "");
  }

  function appendVerifyLine(text) {
    if (!el.verifyOutput) return;
    const node = el.verifyOutput;
    node.textContent = node.textContent ? node.textContent + "\n" + text : text;
    verifyState.lines += 1;
    if (verifyState.lines > VERIFY_MAX_LINES) {
      const lines = node.textContent.split("\n");
      node.textContent = lines.slice(lines.length - VERIFY_MAX_LINES).join("\n");
      verifyState.lines = VERIFY_MAX_LINES;
    }
    node.scrollTop = node.scrollHeight;
  }

  function renderPlan(plan) {
    el.verifyList.textContent = "";
    verifyState.plan = plan || null;
    const steps = plan && plan.steps ? plan.steps : [];
    steps.forEach((step) => {
      const item = document.createElement("div");
      item.className = "verify-item";
      item.dataset.step = step.id;
      item.dataset.available = step.available ? "1" : "0";

      const text = document.createElement("div");
      text.className = "step-text";
      const name = document.createElement("p");
      name.className = "step-name";
      name.textContent = step.name;
      const command = document.createElement("p");
      command.className = "step-command";
      command.textContent = step.available
        ? "$ " + step.command
        : fmt(T.verifyWillSkip, { r: step.skipReason });
      text.append(name, command);

      const chip = document.createElement("span");
      chip.className = "step-chip";
      chip.textContent = step.available ? T.verifyNotRun : T.verifySkipped;

      const run = document.createElement("button");
      run.type = "button";
      run.className = "run-step";
      run.textContent = "\u25b6";
      run.title = T.verifyRunStep;
      run.addEventListener("click", () => startVerify(step.id));

      item.append(text, chip, run);
      el.verifyList.append(item);
    });
    setVerifyButtons();
  }

  async function loadPlan() {
    if (!verifyState.setup || !verifyState.setup.found) return;
    try {
      renderPlan(await call("VerifyPlan"));
    } catch (err) {
      setVerifyStatus(String(err), true);
    }
  }

  async function openVerify() {
    verifyState.from = state.screen === "manage" ? "manage" : "welcome";
    verifyState.plan = null;
    verifyState.lines = 0;
    if (el.verifyOutput) el.verifyOutput.textContent = "";
    if (el.verifyList) el.verifyList.textContent = "";
    setVerifyStatus("", false);
    show("verify");

    try {
      verifyState.setup = await call("VerifySetup");
      verifyState.running = await call("VerifyRunning").catch(() => false);
    } catch (err) {
      verifyState.setup = { found: false, reason: String(err) };
      verifyState.running = false;
    }
    renderVerifySetup();
    setVerifyButtons();

    await loadPlan();
    setVerifyButtons();
  }

  async function startVerify(id) {
    if (verifyState.running) return;
    if (!verifyState.setup || !verifyState.setup.found) return;
    verifyState.running = true;
    verifyState.lines = 0;
    if (el.verifyOutput) el.verifyOutput.textContent = "";
    setVerifyStatus(T.verifyChecking, false);
    setVerifyButtons();
    try {
      // VerifyRun returns once PowerShell has started; the lines and the
      // outcomes arrive as events, and verify:done clears the busy state.
      await call("VerifyRun", id || "");
    } catch (err) {
      verifyState.running = false;
      setVerifyButtons();
      setVerifyStatus(fmt(T.verifyNotStarted, { e: String(err) }), true);
    }
  }

  async function stopVerify() {
    if (el.verifyStop) el.verifyStop.disabled = true;
    try {
      await call("VerifyStop");
    } catch (err) {
      // The run reports its own ending; nothing useful to do here.
      if (el.verifyStop) el.verifyStop.disabled = false;
    }
  }

  async function pickVerifyFolder() {
    try {
      const setup = await call("VerifyPickRoot");
      if (setup) verifyState.setup = setup;
      renderVerifySetup();
      setVerifyButtons();
      if (verifyState.setup && verifyState.setup.found) {
        await loadPlan();
      } else if (el.verifyList) {
        el.verifyList.textContent = "";
      }
      setVerifyButtons();
    } catch (err) {
      setVerifyStatus(String(err), true);
    }
  }

  function closeVerify() {
    show(verifyState.from);
    if (verifyState.from === "manage") refreshManage();
  }

  function subscribeVerify() {
    if (!eventsApi || !eventsApi.EventsOn) return;

    eventsApi.EventsOn("verify:line", (payload) => {
      appendVerifyLine((payload && payload.text) || "");
    });

    eventsApi.EventsOn("verify:step", (step) => {
      if (step && step.status === "running") verifyState.running = true;
      markStep(step);
    });

    eventsApi.EventsOn("verify:done", (res) => {
      verifyState.running = false;
      if (res && res.steps) res.steps.forEach(markStep);
      setVerifyButtons();
      if (!res) return;
      if (res.stopped) {
        setVerifyStatus(T.verifyStopped, true);
        return;
      }
      if (res.error) {
        setVerifyStatus(res.error, true);
        return;
      }
      if (res.summary) {
        setVerifyStatus(
          fmt(T.verifyDone, {
            p: res.summary.passed,
            f: res.summary.failed,
            s: res.summary.skipped,
          }),
          res.summary.failed > 0,
        );
      }
    });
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
    el.path.addEventListener("input", () => renderHint("", false));
    $("#btn-close").addEventListener("click", (event) => {
      if (state.busy) event.stopImmediatePropagation();
    });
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
    if (el.toManage) {
      el.toManage.addEventListener("click", () => {
        show("manage");
        refreshManage();
      });
    }
    if (el.manageBack) el.manageBack.addEventListener("click", () => show("welcome"));
    if (el.manageClose) el.manageClose.addEventListener("click", () => call("QuitApp"));
    if (el.btnDiagnostics) el.btnDiagnostics.addEventListener("click", openDiagnostics);
    if (el.diagBack) {
      el.diagBack.addEventListener("click", () => {
        show("manage");
        refreshManage();
      });
    }
    if (el.diagLogs) el.diagLogs.addEventListener("click", () => call("OpenLogFolder").catch(() => {}));
    if (el.btnRepair) el.btnRepair.addEventListener("click", startRepair);
    if (el.btnRemove) {
      el.btnRemove.addEventListener("click", () => {
        el.removeWarning.textContent = T.removeWarning;
        el.removeConfirm.hidden = false;
      });
    }
    if (el.removeNo) el.removeNo.addEventListener("click", () => (el.removeConfirm.hidden = true));
    if (el.removeYes) el.removeYes.addEventListener("click", runUninstall);
    if (el.btnUpdate) el.btnUpdate.addEventListener("click", checkInstallerUpdate);
    if (el.updateApply) el.updateApply.addEventListener("click", applyInstallerUpdate);

    if (el.toVerify) el.toVerify.addEventListener("click", openVerify);
    if (el.btnVerify) el.btnVerify.addEventListener("click", openVerify);
    if (el.verifyBack) el.verifyBack.addEventListener("click", closeVerify);
    if (el.verifyAll) el.verifyAll.addEventListener("click", () => startVerify(""));
    if (el.verifyStop) el.verifyStop.addEventListener("click", stopVerify);
    if (el.verifyFolder) el.verifyFolder.addEventListener("click", pickVerifyFolder);
    if (el.verifyScript) {
      el.verifyScript.addEventListener("click", () =>
        call("OpenVerifyScript").catch((err) => setVerifyStatus(String(err), true)),
      );
    }
    if (el.verifyLogs) {
      el.verifyLogs.addEventListener("click", () => call("OpenLogFolder").catch(() => {}));
    }

    $("#close-done").addEventListener("click", () => call("QuitApp"));
    $("#close-error").addEventListener("click", () => call("QuitApp"));
    $("#btn-close").addEventListener("click", () => call("QuitApp"));
    $("#btn-min").addEventListener("click", () => call("Minimise"));
  }

  function subscribe() {
    if (!eventsApi || !eventsApi.EventsOn) return;

    subscribeVerify();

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

  // The mark is frontend/dist/logo.png, the project's own file, embedded as it
  // is. There is nothing to fall back to and nothing to re-encode: the image is
  // served straight from the frontend folder.

  async function boot() {
    const ru = lang === "ru";
    T.manage = ru ? "Обслуживание" : "Maintenance";
    T.play = ru ? "Запустить" : "Launch";
    T.welcomeLead = ru ? "Установите лаунчер для Windows. При первом запуске он подготовит Java 8, Minecraft 1.8.9 и клиент Nebula." : "Install the Windows launcher. On first launch it sets up Java 8, Minecraft 1.8.9 and Nebula Client.";
    T.createShortcut = ru ? "Создать ярлыки на рабочем столе и в меню «Пуск»" : "Create desktop and Start menu shortcuts";
    applyI18n();
    const settings = $('section[data-screen="settings"]');
    const title = document.createElement('h2');
    title.textContent = T.settings;
    settings.prepend(title);
    const back = document.createElement('button');
    back.textContent = T.back;
    back.onclick = () => { if (!state.busy) show('welcome'); };
    el.start.before(back);
    el.next.parentNode.prepend(el.next);
    for (const [button, path] of [
      [el.toVerify, 'M3 5h18v14H3z M6 9l3 3-3 3m6 0h5'],
      [el.toManage, 'M3 7h4m4 0h10M3 17h10m4 0h4M7 5h4v4H7zM13 15h4v4h-4z'],
      [el.browse, 'M2 5h8l2 3h10v12H2z'],
      [el.start, 'M12 2v13m-5-5 5 5 5-5M3 15v6h18v-6']
    ]) button.insertAdjacentHTML('afterbegin', `<svg aria-hidden="true" viewBox="0 0 24 24"><path d="${path}"/></svg>`);
    el.stage.setAttribute('role', 'status');
    el.percent.insertAdjacentHTML('afterend', '<p id="transfer"></p>');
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

    if (state.screen !== "boot") return;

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
    verifyTimer: null,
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
      case "DetectExisting":
        return Promise.resolve(mockCandidates());
      case "Health":
        return Promise.resolve(mockHealth());
      case "CheckInstallerUpdate":
        return Promise.resolve({ current: "1.0.0", latest: "1.1.0", available: true, notes: "" });
      case "ApplyInstallerUpdate":
        return Promise.resolve("C:\\Temp\\NebulaInstaller-1.1.0.exe");
      case "Uninstall":
        mock.installed = null;
        return Promise.resolve({ dir: mock.dir, filesRemoved: !args[0], shortcutsRemoved: 2 });
      case "VerifySetup":
        return Promise.resolve(mockVerifySetup());
      case "VerifyPlan":
        return Promise.resolve(mockVerifyPlan());
      case "VerifyRunning":
        return Promise.resolve(false);
      case "VerifyRun":
        return mockVerifyRun(args[0] || "");
      case "VerifyStop":
        clearTimeout(mock.verifyTimer);
        mock.verifyTimer = null;
        emit("verify:done", {
          exitCode: 1,
          stopped: true,
          error: "",
          steps: [{ id: "installer-test", status: "stopped", exit: 0 }],
          summary: { steps: 1, passed: 0, failed: 0, skipped: 0 },
        });
        return Promise.resolve();
      case "VerifyPickRoot":
        return Promise.resolve(mockVerifySetup());
      case "OpenVerifyScript":
        return Promise.resolve(null);
      default:
        return Promise.resolve(null);
    }
  }

  function mockCandidates() {
    return [
      {
        path: mock.dir,
        source: "default",
        installed: mock.installed,
        entrypointPresent: !!mock.installed,
      },
    ];
  }

  function mockHealth() {
    return {
      path: mock.dir,
      exists: true,
      installed: mock.installed,
      entrypoint: mock.dir + "\\Nebula.exe",
      entrypointPresent: !!mock.installed,
      writable: true,
      filesOnDisk: 1284,
      filesRecorded: 1284,
      freeBytes: 214748364800,
      problems: mock.installed ? [] : ["there is no Nebula installation in this folder"],
    };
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

  // The verification mock exists for design review in a plain browser, where
  // no bridge and no PowerShell exist. It prints the same markers the script
  // prints, so the chips are drawn from marker-shaped events only.
  function mockVerifySetup() {
    return {
      found: true,
      root: "C:\\Projects\\Nebula",
      script: "C:\\Projects\\Nebula\\Nebula-Installer\\scripts\\verify-locally.ps1",
      command: "powershell -ExecutionPolicy Bypass -File .\\scripts\\verify-locally.ps1 -Root ..",
      reason: "",
    };
  }

  function mockVerifyPlan() {
    return {
      version: 1,
      root: "C:\\Projects\\Nebula",
      steps: [
        {
          id: "installer-test",
          name: "Installer: go test",
          repo: "Nebula-Installer",
          dir: mock.dir,
          command: "go test -count=1 ./internal/... ./cmd/...",
          needsEnv: "",
          required: false,
          available: true,
          skipReason: "",
        },
        {
          id: "installer-gitleaks",
          name: "Installer: gitleaks (whole history)",
          repo: "Nebula-Installer",
          dir: mock.dir,
          command: "gitleaks detect --no-banner --redact",
          needsEnv: "",
          required: false,
          available: false,
          skipReason: "gitleaks is not in PATH",
        },
        {
          id: "installer-wails-build",
          name: "Installer: wails build (windows/amd64)",
          repo: "Nebula-Installer",
          dir: mock.dir,
          command: "wails build -clean -platform windows/amd64",
          needsEnv: "",
          required: false,
          available: true,
          skipReason: "",
        },
      ],
    };
  }

  function mockVerifyRun(id) {
    const steps = mockVerifyPlan().steps.filter((step) => !id || step.id === id);
    let at = 0;
    const tick = () => {
      if (at >= steps.length) {
        const results = steps.map((step) => ({
          id: step.id,
          status: step.available ? "passed" : "skipped",
          exit: 0,
        }));
        emit("verify:done", {
          exitCode: 0,
          stopped: false,
          error: "",
          steps: results,
          summary: {
            steps: results.length,
            passed: results.filter((result) => result.status === "passed").length,
            failed: 0,
            skipped: results.filter((result) => result.status === "skipped").length,
          },
        });
        return;
      }
      const step = steps[at];
      at += 1;
      emit("verify:step", { id: step.id, status: "running", exit: 0 });
      emit("verify:line", { text: "=== " + step.id });
      emit("verify:line", { text: "    " + step.name });
      emit("verify:line", { text: "    $ " + step.command });
      emit("verify:line", {
        text: (step.available ? "--- PASS: " : "--- SKIP: ") + step.id,
      });
      emit("verify:step", {
        id: step.id,
        status: step.available ? "passed" : "skipped",
        exit: 0,
      });
      mock.verifyTimer = setTimeout(tick, 260);
    };
    mock.verifyTimer = setTimeout(tick, 140);
    return Promise.resolve();
  }

  boot();
})();

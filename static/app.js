// Page behaviour: sheets, sharing and import, search, text size, keeping the
// screen on, and Cook Mode.
//
// Everything is delegated from document and looks elements up when it runs.
// htmx inserts a page's nodes one at a time, so a script inside the page runs
// before the buttons after it exist and cannot attach listeners to them.
(function () {
  "use strict";

  const all = (sel) => Array.from(document.querySelectorAll(sel));

  const store = {
    get(key) {
      try { return JSON.parse(localStorage.getItem(key)); } catch (_) { return null; }
    },
    set(key, value) {
      try { localStorage.setItem(key, JSON.stringify(value)); } catch (_) { /* private mode */ }
    },
  };

  // toast shows a message, with a button if action is given.
  function toast(message, action) {
    const host = document.getElementById("notifications");
    if (!host) return;
    const el = document.createElement("div");
    el.className = "toast";
    el.setAttribute("role", "status");
    const text = document.createElement("span");
    text.className = "flex-1 min-w-0";
    text.textContent = message;
    el.append(text);
    if (action) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "-my-2 -mr-2 min-h-[2.75rem] px-3 text-accent font-semibold shrink-0";
      b.textContent = action.label;
      b.addEventListener("click", () => {
        el.remove();
        action.run();
      });
      el.append(b);
    }
    host.appendChild(el);
    setTimeout(() => el.remove(), 6000);
  }

  document.addEventListener("htmx:responseError", () => toast("Something went wrong. Please try again."));
  document.addEventListener("htmx:sendError", () => toast("Can't reach Béilí. Check your connection and try again."));
  // Sent by the server with HX-Trigger.
  document.addEventListener("beili:toast", (e) => toast(e.detail.value));

  // Photos are linked from recipe sites, which move or block them. Error events
  // do not bubble, hence the capture.
  document.addEventListener("error", (e) => {
    if (e.target instanceof HTMLImageElement) e.target.dataset.broken = "";
  }, true);

  // --- Sheets ---
  //
  // <dialog class="sheet"> opened by [data-open-sheet=id], or as soon as it
  // arrives from the server if it has data-open-now (it is then removed on
  // closing). [data-close-sheet], the backdrop, or following a link closes it.

  function openSheet(dialog) {
    if (!dialog || dialog.open) return;
    dialog.showModal();
    // Otherwise the first item is focused, which looks like it is selected.
    if (!dialog.querySelector("[autofocus]")) {
      dialog.tabIndex = -1;
      dialog.focus();
    }
  }

  function openArrivedSheets() {
    all("dialog[data-open-now]:not([open])").forEach((d) => {
      openSheet(d);
      // Worth it with a keyboard; on a phone it would cover the list.
      const search = d.querySelector('input[type="search"]');
      if (search && matchMedia("(hover: hover)").matches) search.focus();
    });
  }

  document.addEventListener("click", (e) => {
    if (!(e.target instanceof Element)) return;
    const opener = e.target.closest("[data-open-sheet]");
    if (opener) {
      openSheet(document.getElementById(opener.dataset.openSheet));
      return;
    }
    const sheet = e.target.closest("dialog.sheet");
    if (sheet && (e.target === sheet || e.target.closest("[data-close-sheet], a[href]"))) sheet.close();
  });
  document.addEventListener("close", (e) => {
    if (e.target instanceof HTMLDialogElement && e.target.hasAttribute("data-open-now")) e.target.remove();
  }, true);
  // htmx saves the page to restore on Back, which must not include open sheets.
  document.addEventListener("htmx:beforeHistorySave", () => {
    all("dialog.sheet[open]").forEach((d) => d.close());
  });

  // --- Links in and out ---

  async function copyText(text, done) {
    try {
      await navigator.clipboard.writeText(text);
      toast(done);
    } catch (_) {
      toast("Couldn't copy. Press and hold the text instead.");
    }
  }

  async function shareRecipe(button) {
    const url = location.origin + (button.dataset.shareRecipe || location.pathname);
    if (navigator.share && matchMedia("(pointer: coarse)").matches) {
      try {
        await navigator.share({ title: button.dataset.shareTitle, url });
        return;
      } catch (e) {
        if (e.name === "AbortError") return; // closed the share menu
      }
    }
    copyText(url, "Link copied");
  }

  // The address other apps send recipes to, as this device reaches the app.
  function fillShareAddress() {
    all("[data-share-address]").forEach((el) => {
      el.textContent = location.origin + el.dataset.shareAddress;
    });
  }

  let lastImport = "";
  function importFrom(field, again) {
    const url = field.value.trim();
    if (!url || !field.checkValidity() || (url === lastImport && !again)) return;
    lastImport = url;
    htmx.trigger(field, "import");
  }

  async function pasteLink(button) {
    const field = document.getElementById(button.dataset.pasteInto);
    let text = "";
    try {
      text = await navigator.clipboard.readText();
    } catch (_) { /* refused, or not supported */ }
    const link = text.match(/https?:\/\/\S+/);
    if (!link) {
      field.focus();
      if (text) toast("There's no link on the clipboard.");
      return;
    }
    field.value = link[0];
    if (field.id === "import_url") importFrom(field, true);
    else field.form.requestSubmit();
  }

  // ?import_url=… (used by the bookmarklet and for videos) fills in the field.
  function importFromAddress() {
    if (document.readyState !== "complete") { // htmx is not listening yet
      window.addEventListener("load", importFromAddress, { once: true });
      return;
    }
    const field = document.getElementById("import_url");
    const url = new URLSearchParams(location.search).get("import_url");
    if (!field || field.value || !url || url === lastImport) return;
    field.value = url;
    importFrom(field);
  }

  document.addEventListener("change", (e) => {
    if (e.target.id === "import_url") importFrom(e.target);
  });
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Enter" || e.target.id !== "import_url") return;
    e.preventDefault(); // would save the empty form
    importFrom(e.target, true);
    e.target.blur();
  });
  document.addEventListener("click", (e) => {
    if (!(e.target instanceof Element)) return;
    const hit = (sel) => e.target.closest(sel);
    let b;
    if ((b = hit("[data-share-recipe]"))) shareRecipe(b);
    else if ((b = hit("[data-paste-into]"))) pasteLink(b);
    else if ((b = hit("[data-copy-from]"))) copyText(document.getElementById(b.dataset.copyFrom).textContent, "Copied");
    else if (hit("[data-import-now]")) importFrom(document.getElementById("import_url"), true);
  });

  // --- Steppers ---

  document.addEventListener("click", (e) => {
    const b = e.target instanceof Element && e.target.closest("[data-step-servings]");
    if (!b) return;
    const box = b.closest("[data-servings-stepper]");
    const input = box.querySelector("input");
    const n = Math.max(1, (parseInt(input.value, 10) || 4) + Number(b.dataset.stepServings));
    input.value = String(n);
    box.querySelector("output").textContent = String(n);
  });

  // --- Plan ---
  //
  // The toast is shown on the tap, not when the request ends: the response
  // replaces the button, and htmx sends no event from an element that is gone.

  document.addEventListener("click", (e) => {
    const b = e.target instanceof Element && e.target.closest("[data-remove-planned]");
    if (!b) return;
    const d = { ...b.dataset };
    const undo = d.mealId && {
      label: "Undo",
      run() {
        const values = { date: d.date, meal_type: d.mealType, meal_id: d.mealId, view: d.view };
        if (d.servings) values.servings = d.servings;
        if (d.leftover === "true") values.is_leftover = "true";
        htmx.ajax("POST", d.planUrl, { target: d.cell, swap: "outerHTML", values });
      },
    };
    toast("Removed from plan", undo || undefined);
  });

  // --- Filters ---

  // Bring the chosen chip into view in rows that scroll sideways.
  function revealChosen() {
    all(".scroll-row").forEach((row) => {
      const chosen = row.querySelector('[aria-pressed="true"], [aria-current="true"]');
      if (!chosen || row.scrollWidth <= row.clientWidth) return;
      row.scrollLeft = chosen.offsetLeft - (row.clientWidth - chosen.offsetWidth) / 2;
    });
  }

  // --- Text size ---

  const SIZES = [0.85, 1, 1.15, 1.3, 1.5, 1.75];
  const SIZE_KEY = "recipe-text-size";
  let size = store.get(SIZE_KEY);
  if (!Number.isInteger(size) || !(size in SIZES)) size = 1;

  function renderSize() {
    document.documentElement.style.setProperty("--recipe-scale", SIZES[size]);
    all("[data-text-size]").forEach((b) => {
      b.disabled = !((size + Number(b.dataset.textSize)) in SIZES);
    });
  }

  function changeSize(by) {
    if (!((size + by) in SIZES)) return;
    size += by;
    store.set(SIZE_KEY, size);
    renderSize();
  }

  // --- Keep the screen on ---
  //
  // Safari only grants a wake lock during a tap, and drops it whenever the page
  // is hidden. So besides asking on load (enough for other browsers), ask on
  // every tap while a page that wants it is open.

  const AWAKE_KEY = "keep-screen-on";
  const RECIPE_URL = /\/meals\/(?!new\b|import\b|export\b)[^/?#]+(\/cook)?([?#]|$)/;
  let lock = null;
  let asking = false;
  let openingUntil = 0; // a recipe page is on its way until this time

  const awakeOff = () => store.get(AWAKE_KEY) === false;
  const awakeWanted = () =>
    !awakeOff() &&
    document.visibilityState === "visible" &&
    (Date.now() < openingUntil || document.querySelector("[data-keep-awake]") !== null);

  async function syncAwake() {
    if (awakeWanted()) {
      if (!lock && !asking && "wakeLock" in navigator) {
        asking = true;
        try {
          const l = await navigator.wakeLock.request("screen");
          l.addEventListener("release", () => {
            if (lock === l) lock = null;
            renderAwake();
          });
          lock = l.released ? null : l;
        } catch (_) { /* refused: the next tap asks again */ }
        asking = false;
        // The page may have changed while the browser was deciding.
        if (lock && !awakeWanted()) lock.release();
      }
    } else if (lock) {
      lock.release();
    }
    renderAwake();
  }

  function renderAwake() {
    all("[data-awake-toggle]").forEach((b) => {
      b.dataset.state = lock ? "on" : "off";
      b.setAttribute("aria-pressed", String(!!lock));
      b.title = lock ? "The screen will stay on" : "Keep screen on";
      const label = b.querySelector("[data-awake-label]");
      if (label) label.textContent = lock ? "Screen stays on" : "Keep screen on";
    });
  }

  async function toggleAwake() {
    if (!("wakeLock" in navigator)) {
      toast("This browser can't keep the screen on. On iPhone it needs iOS 16.4 or later, or 18.4 from the Home Screen.");
      return;
    }
    const turnOn = !lock;
    store.set(AWAKE_KEY, turnOn);
    await syncAwake();
    if (turnOn && !lock && !asking) {
      toast("Your device refused to keep the screen on. Low Power Mode can cause this.");
    }
  }

  function onTap(e) {
    if (!(e.target instanceof Element) || e.target.closest("[data-awake-toggle]")) return;
    const link = e.target.closest("[hx-get], a[href]");
    if (link && RECIPE_URL.test(link.getAttribute("hx-get") || link.getAttribute("href"))) {
      openingUntil = Date.now() + 10000;
      setTimeout(syncAwake, 10100);
    }
    if (!lock && awakeWanted()) syncAwake();
  }
  document.addEventListener("click", onTap, true);
  // iOS sends no click for taps on plain text.
  document.addEventListener("touchend", onTap, { capture: true, passive: true });
  document.addEventListener("visibilitychange", syncAwake);

  // --- Timers ---
  //
  // Kept outside Cook Mode so a running timer survives leaving it, reloading,
  // or opening another recipe.

  const TIMERS_KEY = "cook-timers";
  const RING_FOR = 2 * 60 * 1000;
  let timers = (store.get(TIMERS_KEY) || []).filter((t) => t && t.end > Date.now() - 60 * 60 * 1000);
  let ticking = null;
  let audio = null;
  let lastBeep = 0;

  function unlockAudio() {
    const Ctx = window.AudioContext || window.webkitAudioContext;
    if (!Ctx) return;
    try {
      // Play over music instead of stopping it.
      if (navigator.audioSession) navigator.audioSession.type = "transient";
    } catch (_) { /* not supported */ }
    audio = audio || new Ctx();
    if (audio.state !== "running") audio.resume().catch(() => {});
  }

  function beep() {
    if (navigator.vibrate) navigator.vibrate([200, 100, 200]);
    if (!audio) return;
    if (audio.state !== "running") audio.resume().catch(() => {});
    [0, 0.25, 0.5].forEach((at) => {
      const osc = audio.createOscillator();
      const gain = audio.createGain();
      const t = audio.currentTime + at;
      osc.frequency.value = 880;
      gain.gain.setValueAtTime(0.0001, t);
      gain.gain.exponentialRampToValueAtTime(0.5, t + 0.02);
      gain.gain.exponentialRampToValueAtTime(0.0001, t + 0.18);
      osc.connect(gain).connect(audio.destination);
      osc.start(t);
      osc.stop(t + 0.2);
    });
  }

  function clock(ms) {
    const s = Math.max(0, Math.ceil(ms / 1000));
    const pad = (n) => String(n).padStart(2, "0");
    const h = Math.floor(s / 3600);
    const m = Math.floor((s % 3600) / 60);
    return (h ? h + ":" + pad(m) : m) + ":" + pad(s % 60);
  }

  function startTimer(button) {
    unlockAudio();
    const root = button.closest("[data-cook]");
    const slide = button.closest("[data-cook-slide]");
    const step = Array.from(root.querySelectorAll("[data-cook-slide]")).indexOf(slide);
    const nth = Array.from(slide.querySelectorAll("[data-start-timer]")).indexOf(button);
    const id = [root.dataset.cook, step, nth].join(":");
    const running = timers.find((t) => t.id === id);
    if (running && running.end > Date.now()) return; // a second tap must not restart it
    timers = timers.filter((t) => t !== running);
    timers.push({
      id, step,
      meal: root.dataset.cook,
      name: root.dataset.cookName,
      text: button.textContent,
      end: Date.now() + Number(button.dataset.startTimer) * 1000,
    });
    saveTimers();
  }

  function saveTimers() {
    store.set(TIMERS_KEY, timers);
    renderTimers();
  }

  function timerButton(action, id, text, label) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "min-h-[2.75rem] px-3 rounded-xl bg-black/10 dark:bg-white/10 font-semibold shrink-0";
    b.dataset[action] = id;
    b.textContent = text;
    b.setAttribute("aria-label", label);
    return b;
  }

  // renderTimers draws the running timers in Cook Mode, or in the corner of any
  // other page, so that one can always be stopped.
  function renderTimers() {
    all("[data-timer]").forEach((el) => el.remove());
    const cookRoot = document.querySelector("[data-cook]");
    const host = document.querySelector("[data-timers]") || document.getElementById("notifications");
    if (host) {
      timers.forEach((t) => {
        const here = cookRoot && cookRoot.dataset.cook === t.meal;
        const row = document.createElement("div");
        row.dataset.timer = t.id;
        const info = document.createElement(here ? "button" : "div");
        info.className = "flex-1 min-w-0 text-left";
        if (here) {
          info.type = "button";
          info.dataset.goStep = t.step;
        }
        const time = document.createElement("span");
        time.dataset.timerTime = "";
        time.className = "block text-xl font-bold tabular-nums";
        const what = document.createElement("span");
        what.className = "block text-xs truncate";
        what.textContent = (here ? "" : t.name + " · ") + "Step " + (t.step + 1) + " · " + t.text;
        info.append(time, what);
        row.append(
          info,
          timerButton("timerAdd", t.id, "+1 min", "Add a minute"),
          timerButton("timerStop", t.id, "✕", "Stop timer"),
        );
        host.appendChild(row);
      });
    }
    tick();
    if (timers.length && !ticking) ticking = setInterval(tick, 250);
    if (!timers.length && ticking) {
      clearInterval(ticking);
      ticking = null;
    }
  }

  function tick() {
    const now = Date.now();
    let ring = false;
    timers.forEach((t) => {
      const done = now >= t.end;
      if (done && now - t.end < RING_FOR) ring = true;
      const row = all("[data-timer]").find((el) => el.dataset.timer === t.id);
      if (!row) return;
      if (row.dataset.done !== String(done)) {
        row.dataset.done = String(done);
        row.className = "flex items-center gap-2 px-4 py-2 rounded-2xl shadow-float border " +
          (done ? "cook-timer-done bg-accent border-accent text-white" : "bg-surface-2 border-ui-border text-ui-text");
        if (done) row.setAttribute("role", "alert"); else row.removeAttribute("role");
      }
      const text = done ? "Time's up" : clock(t.end - now);
      const time = row.querySelector("[data-timer-time]");
      if (time.textContent !== text) time.textContent = text;
    });
    if (ring && now - lastBeep > 1500) {
      lastBeep = now;
      beep();
    }
  }

  function addMinute(id) {
    unlockAudio();
    const t = timers.find((x) => x.id === id);
    if (t) t.end = Math.max(t.end, Date.now()) + 60000;
    saveTimers();
  }

  function stopTimer(id) {
    timers = timers.filter((t) => t.id !== id);
    saveTimers();
  }

  // --- Cook Mode ---

  const RESUME_WITHIN = 6 * 60 * 60 * 1000;
  let cook = null;

  function initCook() {
    const root = document.querySelector("[data-cook]");
    if (cook && cook.root === root) return;
    if (cook) cook.resize.disconnect();
    cook = null;
    if (!root) return;

    const track = root.querySelector("[data-cook-track]");
    const slides = Array.from(root.querySelectorAll("[data-cook-slide]"));
    const key = "cook-" + root.dataset.cook;
    let saved = store.get(key);
    const steps = slides.length - 1; // the last slide is the finish
    if (!saved || Date.now() - saved.at > RESUME_WITHIN || saved.step >= steps) saved = null;

    cook = {
      root, track, slides, steps, key,
      step: saved ? saved.step : 0,
      checked: new Set(saved ? saved.checked : []),
      target: null, // step being scrolled to by a button
      resize: new ResizeObserver(() => scrollToStep(cook.step, "instant")),
    };
    root.querySelectorAll("[data-ingredient]").forEach((li) => {
      li.querySelector("[data-ingredient-check]").checked = cook.checked.has(li.dataset.ingredient);
    });
    track.addEventListener("scroll", onTrackScroll, { passive: true });
    track.addEventListener("touchstart", () => { cook.target = null; }, { passive: true });
    cook.resize.observe(track);
    showStep(cook.step);
    scrollToStep(cook.step, "instant");
  }

  function saveCook() {
    store.set(cook.key, { step: cook.step, at: Date.now(), checked: Array.from(cook.checked) });
  }

  function scrollToStep(i, behavior) {
    cook.track.scrollTo({ left: cook.slides[i].offsetLeft, behavior });
  }

  // showStep updates everything around the slides to match step i.
  function showStep(i) {
    const finished = i === cook.steps;
    cook.step = i;
    // Keep keyboard and screen reader users on the visible step.
    cook.slides.forEach((s, n) => { s.inert = n !== i; });
    cook.root.querySelector("[data-cook-position]").textContent =
      finished ? "Finished" : "Step " + (i + 1) + " of " + cook.steps;
    cook.root.querySelectorAll("[data-go-step]").forEach((b) => {
      if (b.closest("[data-cook-sheet], [data-timer]")) return;
      const n = Number(b.dataset.goStep);
      b.toggleAttribute("data-done", n <= i);
      if (n === i) b.setAttribute("aria-current", "step"); else b.removeAttribute("aria-current");
    });
    cook.root.querySelector('[data-cook-move="-1"]').disabled = i === 0;
    const next = cook.root.querySelector('[data-cook-move="1"]');
    next.disabled = finished;
    next.textContent = i >= cook.steps - 1 ? "Finish" : "Next";
    saveCook();
  }

  function goToStep(i) {
    i = Math.min(Math.max(i, 0), cook.slides.length - 1);
    cook.slides[i].scrollTop = 0;
    cook.target = i;
    showStep(i);
    const still = matchMedia("(prefers-reduced-motion: reduce)").matches;
    scrollToStep(i, still ? "instant" : "smooth");
  }

  function onTrackScroll() {
    if (!cook || !cook.track.clientWidth) return;
    const at = Math.round(cook.track.scrollLeft / cook.track.clientWidth);
    if (cook.target !== null) {
      if (at === cook.target) cook.target = null;
      return; // passing other steps on the way
    }
    if (at !== cook.step && cook.slides[at]) showStep(at);
  }

  function showIngredients(button) {
    const sheet = cook.root.querySelector("[data-cook-sheet]");
    const which = button.dataset.showIngredients;
    const only = which === "all" ? null : which.split(",");
    sheet.querySelectorAll("[data-ingredient]").forEach((li) => {
      li.classList.toggle("hidden", only !== null && !only.includes(li.dataset.ingredient));
    });
    sheet.querySelector("[data-sheet-all]").classList.toggle("hidden", only === null);
    sheet.querySelector("[data-sheet-title]").textContent = only === null ? "Ingredients" : only.length > 1 ? "Could be any of these" : "Ingredient";
    sheet.toggleAttribute("data-filtered", only !== null);
    if (!sheet.open) sheet.showModal();
    sheet.querySelector("[data-sheet-title]").focus();
    sheet.scrollTop = 0;
  }

  const closeSheet = () => cook.root.querySelector("[data-cook-sheet]").close();

  // --- Events ---

  document.addEventListener("click", (e) => {
    if (!(e.target instanceof Element)) return;
    const hit = (sel) => e.target.closest(sel);
    let b;
    if ((b = hit("[data-text-size]"))) changeSize(Number(b.dataset.textSize));
    else if (hit("[data-awake-toggle]")) toggleAwake();
    else if ((b = hit("[data-timer-add]"))) addMinute(b.dataset.timerAdd);
    else if ((b = hit("[data-timer-stop]"))) stopTimer(b.dataset.timerStop);
    else if (!cook) return;
    else if ((b = hit("[data-start-timer]"))) startTimer(b);
    else if ((b = hit("[data-show-ingredients]"))) showIngredients(b);
    else if ((b = hit("[data-go-step]"))) {
      closeSheet();
      goToStep(Number(b.dataset.goStep));
    } else if ((b = hit("[data-cook-move]"))) goToStep(cook.step + Number(b.dataset.cookMove));
    else if (hit("[data-sheet-close]") || e.target.matches("[data-cook-sheet]")) closeSheet(); // or the backdrop
  });

  document.addEventListener("change", (e) => {
    if (!cook || !e.target.matches("[data-ingredient-check]")) return;
    const id = e.target.closest("[data-ingredient]").dataset.ingredient;
    if (e.target.checked) cook.checked.add(id); else cook.checked.delete(id);
    saveCook();
  });

  document.addEventListener("keydown", (e) => {
    if (!cook || e.altKey || e.ctrlKey || e.metaKey || cook.root.querySelector("dialog[open]")) return;
    if (e.key === "ArrowRight") goToStep(cook.step + 1);
    else if (e.key === "ArrowLeft") goToStep(cook.step - 1);
    else return;
    e.preventDefault();
  });

  function pageChanged() {
    openArrivedSheets();
    revealChosen();
    fillShareAddress();
    importFromAddress();
    renderSize();
    initCook();
    if (document.querySelector("[data-keep-awake]")) openingUntil = 0;
    syncAwake();
    renderTimers();
  }
  document.addEventListener("htmx:afterSettle", (e) => {
    // Back restores its own scroll position and does not come through here.
    if (e.detail.target && e.detail.target.id === "main-content") {
      window.scrollTo(0, 0);
      const h1 = e.detail.target.querySelector("h1");
      if (h1) document.title = h1.textContent.trim() + " — Béilí";
    }
    pageChanged();
  });
  document.addEventListener("htmx:historyRestore", pageChanged);
  pageChanged();
})();

/* 05 · Cogitamus Lesson Press Interactions:
 * 1. Evidence workbench tabs (Radial Replay + Memoria Vote-Bank Blend)
 * 2. Build-verified 1,152-decision Collective & 2,048-case Cogito SVG replay + hash routing
 * 3. Live Memoria vote-bank posterior blender (T=8.0, WeightsDigest lock, tamper fail-safe)
 * 4. Filterable 34-lab catalog + identity-state header badge sync
 */
(function () {
  "use strict";

  var CASES = {
    before: {
      page: 0,
      phase: 0,
      hash: "#collective/before",
      title: "Collective · Before Teaching",
      note: "Frozen 2,459-parameter listener sees zero lessons — chance performance across 72 synthetic worlds x 16 queries (384 / 1,152).",
      control: "Baseline prior before any signed Fari teach frame arrives. All 2,459 weights remain frozen."
    },
    taught: {
      page: 0,
      phase: 1,
      hash: "#collective",
      title: "Collective · Four Signed Lessons",
      note: "Two independent teachers send 2 boundary examples each over signed Fari frames. Accuracy rises from 33.3% to 100% (1,152 / 1,152) with zero weight updates.",
      control: "Fixed rule teaching.Boundaries.Route tied at 1,152 / 1,152 across all three seeds on a Mac."
    },
    reset: {
      page: 0,
      phase: 2,
      hash: "#collective/reset",
      title: "Collective · After Memory Clear",
      note: "Clearing the 4 lessons drops accuracy back to exactly 384 / 1,152 (33.3%) — proving knowledge lived in context, not weights.",
      control: "Swapping lessons from another world gives 397 / 1,152 (34.5%)."
    },
    cogito: {
      page: 1,
      phase: 1,
      hash: "#cogito",
      title: "Cogito · One Question Before Patch",
      note: "25-parameter scorer spends 1 clarification question ('Does first attempt count?') across 2,048 synthetic retry and permission cases.",
      control: "Fixed rule teaching.Coverage ties at 2,048 / 2,048; silence drops to 1,024; swapped replies drop to 0."
    },
    silent: {
      page: 1,
      phase: 0,
      hash: "#cogito/silent",
      title: "Cogito · Silent Control",
      note: "Without a reply, the same patch goes to both paired projects. Only half (1,024 / 2,048) pass their hidden tests.",
      control: "Confirms the question resolves real ambiguity; fixed coverage rule ties when given the same clue."
    },
    swapped: {
      page: 1,
      phase: 2,
      hash: "#cogito/swapped",
      title: "Cogito · Swapped Replies",
      note: "Exchanging the binary reply between paired projects flips every single patch selection into failure — 0 / 2,048 passing.",
      control: "Proves causal sensitivity to the received Fari clarify frame."
    }
  };

  function initStepBadge() {
    var stepPill = document.getElementById("cg-press-step");
    if (!stepPill) return;
    document.addEventListener("catena:identity-state", function (ev) {
      if (!ev || !ev.detail || ev.detail.slug !== "cogitamus") return;
      var v = Number(ev.detail.state || 0);
      stepPill.textContent = v === 5 ? "CONTROL: TIE (1,152)" : ("LESSONS: 0" + v + " / 04");
    });
  }

  function initWorkbench() {
    var wbTabs = document.querySelectorAll("[data-wb-tab]");
    var wbPanels = document.querySelectorAll("[data-wb-panel]");

    function selectTab(target) {
      for (var j = 0; j < wbTabs.length; j++) {
        var on = wbTabs[j].getAttribute("data-wb-tab") === target;
        wbTabs[j].setAttribute("aria-selected", String(on));
        wbTabs[j].classList.toggle("is-active", on);
      }
      for (var k = 0; k < wbPanels.length; k++) {
        wbPanels[k].hidden = wbPanels[k].getAttribute("data-wb-panel") !== target;
      }
    }

    for (var i = 0; i < wbTabs.length; i++) {
      wbTabs[i].addEventListener("click", function (ev) {
        selectTab(ev.currentTarget.getAttribute("data-wb-tab"));
      });
    }

    var fig = document.querySelector(".cg-radial-box figure");
    var marks = document.querySelectorAll("#dots > g");
    var scores = fig && fig.dataset.scores ? JSON.parse(fig.dataset.scores) : [[384, 1152, 384], [1024, 2048, 0]];
    var pctEl = document.querySelector(".cg-radial-box figcaption strong");
    var fracEl = document.querySelector(".cg-radial-box figcaption span");
    var titleEl = document.getElementById("cg-case-title");
    var noteEl = document.getElementById("cg-case-note");
    var ctrlEl = document.getElementById("cg-case-ctrl");
    var caseBtns = document.querySelectorAll("[data-cg-case]");
    var fmt = new Intl.NumberFormat("en-US");
    var pctFmt = new Intl.NumberFormat("en-US", { style: "percent", maximumFractionDigits: 1 });

    function renderCase(key, updateHash) {
      var c = CASES[key] || CASES.taught;
      var page = c.page;
      var phase = c.phase;

      if (marks.length === 2) {
        var count = scores[page][phase];
        var total = Number(marks[page].dataset.total);
        for (var m = 0; m < marks.length; m++) {
          marks[m].setAttribute("display", m === page ? "inline" : "none");
        }
        var children = marks[page].children;
        if (children.length >= 2) {
          children[0].classList.toggle("correct", count >= Number(marks[page].dataset.low));
          children[1].classList.toggle("correct", count === total);
        }
        if (pctEl) pctEl.textContent = pctFmt.format(count / total);
        if (fracEl) fracEl.textContent = fmt.format(count) + " / " + fmt.format(total);
      }

      if (titleEl) titleEl.textContent = c.title;
      if (noteEl) noteEl.textContent = c.note;
      if (ctrlEl) ctrlEl.textContent = c.control;

      for (var b = 0; b < caseBtns.length; b++) {
        var active = caseBtns[b].getAttribute("data-cg-case") === key;
        caseBtns[b].setAttribute("aria-pressed", String(active));
        caseBtns[b].classList.toggle("is-active", active);
      }
      if (updateHash && c.hash) {
        try {
          history.replaceState(null, "", c.hash);
        } catch (_err) {}
      }
    }

    for (var cb = 0; cb < caseBtns.length; cb++) {
      caseBtns[cb].addEventListener("click", function (ev) {
        renderCase(ev.currentTarget.getAttribute("data-cg-case"), true);
      });
    }

    function applyHashRoute() {
      var raw = (location.hash || "").slice(1);
      if (!raw) {
        renderCase("taught", false);
        return;
      }
      var parts = raw.split("/");
      var id = parts[0];
      var cond = parts[1] || "";
      if (id === "notes" || id === "teaching" || id === "patch" || id === "replicate") {
        if (id !== "notes") {
          var det = document.getElementById(id);
          if (det) det.open = true;
        }
        renderCase("taught", false);
        return;
      }
      if (id === "collective") {
        selectTab("radial");
        var ck = cond === "before" ? "before" : (cond === "reset" ? "reset" : "taught");
        renderCase(ck, false);
        var wb = document.getElementById("workbench");
        if (wb && wb.scrollIntoView) wb.scrollIntoView();
        return;
      }
      if (id === "cogito") {
        selectTab("radial");
        var gk = cond === "silent" ? "silent" : (cond === "swapped" ? "swapped" : "cogito");
        renderCase(gk, false);
        var wb2 = document.getElementById("workbench");
        if (wb2 && wb2.scrollIntoView) wb2.scrollIntoView();
        return;
      }
      renderCase("taught", false);
    }

    window.addEventListener("hashchange", applyHashRoute);
    applyHashRoute();

    /* Live Memoria Vote-Bank Posterior Blender (handoff/blend.go exact formula) */
    var tempSlider = document.getElementById("cg-temp-slider");
    var tempVal = document.getElementById("cg-temp-val");
    var modeBtns = document.querySelectorAll("[data-blend-mode]");
    var statusEl = document.getElementById("cg-blend-status");
    var mode = "verified";
    var LOGITS = [0.65, 0.25, 0.40];
    var VOTES_VERIFIED = [1, 2, 13];

    function softmax(logits, T, votes) {
      var m = Math.max(logits[0], logits[1], logits[2]);
      var w = [0, 0, 0];
      var sum = 0;
      for (var idx = 0; idx < 3; idx++) {
        var mult = votes ? (1 + votes[idx]) : 1;
        w[idx] = Math.exp((logits[idx] - m) / T) * mult;
        sum += w[idx];
      }
      return [w[0] / sum, w[1] / sum, w[2] / sum];
    }

    function renderBlend() {
      var T = tempSlider ? Number(tempSlider.value) : 8.0;
      if (tempVal) tempVal.textContent = "T = " + T.toFixed(1);

      var probs;
      var usedTeacher = false;
      var reason = "";
      if (mode === "verified") {
        probs = softmax(LOGITS, T, VOTES_VERIFIED);
        usedTeacher = true;
      } else if (mode === "unseen") {
        probs = softmax(LOGITS, 1.0, null);
        reason = "unseen_context (support == 0) -> bare frozen student (T = 1.0)";
      } else {
        probs = softmax(LOGITS, 1.0, null);
        reason = "tampered_or_unverified (ErrDigestMismatch) -> fail-safe bare fallback";
      }

      var maxIdx = 0;
      if (probs[1] > probs[maxIdx]) maxIdx = 1;
      if (probs[2] > probs[maxIdx]) maxIdx = 2;

      var syms = ["A", "B", "C"];
      for (var s = 0; s < syms.length; s++) {
        var sym = syms[s];
        var fill = document.getElementById("cg-bar-" + sym);
        var pct = document.getElementById("cg-pct-" + sym);
        var p = (probs[s] * 100).toFixed(1) + "%";
        if (fill) {
          fill.style.width = p;
          fill.classList.toggle("is-top", s === maxIdx);
        }
        if (pct) pct.textContent = p;
      }

      if (statusEl) {
        statusEl.className = "cg-status-box" + (usedTeacher ? "" : " is-warn");
        statusEl.textContent = "";
        var lead = document.createElement("strong");
        if (usedTeacher) {
          lead.textContent = "Verified SHA-256 Pin · UsedTeacher = true: ";
          statusEl.appendChild(lead);
          var c1 = document.createElement("code");
          c1.textContent = "cogitamus-votes-v1";
          statusEl.appendChild(c1);
          statusEl.appendChild(document.createTextNode(" votes "));
          var c2 = document.createElement("code");
          c2.textContent = "[1, 2, 13]";
          statusEl.appendChild(c2);
          statusEl.appendChild(document.createTextNode(" blended at "));
          var c3 = document.createElement("code");
          c3.textContent = "T=" + T.toFixed(1);
          statusEl.appendChild(c3);
          statusEl.appendChild(document.createTextNode(" shift choice from bare A to teacher-supported " + syms[maxIdx] + ". "));
          var c4 = document.createElement("code");
          c4.textContent = "LinearFrozenStudent.WeightsDigest()";
          statusEl.appendChild(c4);
          statusEl.appendChild(document.createTextNode(" remains byte-identical."));
        } else {
          lead.textContent = "Abstained (UsedTeacher = false · Abstained = true): ";
          statusEl.appendChild(lead);
          var rc = document.createElement("code");
          rc.textContent = 'FallbackReason: "' + reason + '"';
          statusEl.appendChild(rc);
          statusEl.appendChild(document.createTextNode(". Planner returns exact "));
          var bs = document.createElement("code");
          bs.textContent = "BareSoftmax(logits)";
          statusEl.appendChild(bs);
          statusEl.appendChild(document.createTextNode(" without flattening logits or mutating frozen weights."));
        }
      }

      for (var mIdx = 0; mIdx < modeBtns.length; mIdx++) {
        var isMode = modeBtns[mIdx].getAttribute("data-blend-mode") === mode;
        modeBtns[mIdx].setAttribute("aria-pressed", String(isMode));
        modeBtns[mIdx].classList.toggle("is-active", isMode);
      }
    }

    if (tempSlider) tempSlider.addEventListener("input", renderBlend);
    for (var mb = 0; mb < modeBtns.length; mb++) {
      modeBtns[mb].addEventListener("click", function (ev) {
        mode = ev.currentTarget.getAttribute("data-blend-mode");
        renderBlend();
      });
    }
    renderBlend();
  }

  function initLabFilter() {
    var btns = document.querySelectorAll("[data-lab-filter]");
    var cards = document.querySelectorAll(".cg-lab-card");
    for (var i = 0; i < btns.length; i++) {
      btns[i].addEventListener("click", function (ev) {
        var cat = ev.currentTarget.getAttribute("data-lab-filter");
        for (var j = 0; j < btns.length; j++) {
          var on = btns[j].getAttribute("data-lab-filter") === cat;
          btns[j].setAttribute("aria-pressed", String(on));
          btns[j].classList.toggle("is-active", on);
        }
        for (var k = 0; k < cards.length; k++) {
          var cats = (cards[k].getAttribute("data-lab-cat") || "").split(/\s+/);
          cards[k].hidden = !(cat === "all" || cats.indexOf(cat) !== -1);
        }
      });
    }
  }

  function boot() {
    initStepBadge();
    initWorkbench();
    initLabFilter();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", boot);
  } else {
    boot();
  }
})();

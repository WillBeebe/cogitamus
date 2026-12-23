/* 05 · Cogitamus Interactions:
 * 1. The thinking loop’s yield suggestion (exact cogitamus-local-linear/v1 formula)
 * 2. Evidence workbench tabs (Radial Replay + Memoria Vote-Bank Blend)
 * 3. Build-verified 1,152-decision Collective & 2,048-case Cogito SVG replay + hash routing
 * 4. Live Memoria vote-bank posterior blender (T=8.0, WeightsDigest lock, tampered counts are ignored)
 * 5. Filterable 34-lab catalog + identity-state step tag sync
 */
(function () {
  "use strict";

  var CASES = {
    before: {
      page: 0,
      phase: 0,
      hash: "#collective/before",
      title: "Before any lessons",
      note: "The model hasn’t seen a single lesson. It gets 384 of 1,152 right. With three routes to choose from, that’s what guessing gets you.",
      control: "This is the score everything else has to beat."
    },
    taught: {
      page: 0,
      phase: 1,
      hash: "#collective",
      title: "After four lessons",
      note: "Two teachers sent two examples each. Now it gets all 1,152 right, and nothing inside it changed.",
      control: "A plain rule, given the same four examples, also got all 1,152."
    },
    reset: {
      page: 0,
      phase: 2,
      hash: "#collective/reset",
      title: "Lessons cleared",
      note: "Take the four messages away and it’s back to exactly 384. What it knew was in the messages, not in the model.",
      control: "With lessons from the wrong puzzle it gets 397."
    },
    cogito: {
      page: 1,
      phase: 1,
      hash: "#cogito",
      title: "It gets an answer",
      note: "Cogito asks one question, such as \u201cDoes the first try count?\u201d Then it picks a repair. All 2,048 are right.",
      control: "A plain rule that asks the same question also gets all 2,048."
    },
    silent: {
      page: 1,
      phase: 0,
      hash: "#cogito/silent",
      title: "Nobody answers",
      note: "Without an answer it has to give both projects the same repair. That’s right for one of them, so it gets half: 1,024.",
      control: "So the question was worth asking."
    },
    swapped: {
      page: 1,
      phase: 2,
      hash: "#cogito/swapped",
      title: "Answers swapped",
      note: "Each project gets the other one’s answer. Now every single repair is wrong: 0 of 2,048.",
      control: "So it really was listening to the answer."
    }
  };

  function initStepBadge() {
    var stepPill = document.getElementById("cg-press-step");
    if (!stepPill) return;
    document.addEventListener("catena:identity-state", function (ev) {
      if (!ev || !ev.detail || ev.detail.slug !== "cogitamus") return;
      var v = Number(ev.detail.state || 0);
      stepPill.textContent = v === 5 ? "The plain rule ties" : v === 0 ? "No lessons yet" : (v + " of 4 lessons passed");
    });
  }

  /* Exact yield score from nectere@v2.0.0 internal/turnloop/collective/cogitamus.go */
  function initLoopCalc() {
    var swBlocked = document.getElementById("sig-blocked");
    var swSafe = document.getElementById("sig-safe");
    var swIdle = document.getElementById("sig-idle");
    var swWait = document.getElementById("sig-wait");
    if (!swBlocked || !swSafe || !swIdle || !swWait) return;

    var idleWt = document.getElementById("sig-idle-wt");
    var pctEl = document.getElementById("loop-pct");
    var verdictEl = document.getElementById("loop-verdict");
    var barEl = document.getElementById("loop-bar");
    var mathEl = document.getElementById("loop-math");
    var explainEl = document.getElementById("loop-explain");

    function update() {
      var blocked = swBlocked.checked;
      var safe = swSafe.checked;
      var idle = swIdle.checked;
      var waited = swWait.checked;

      var logit = -1.8;
      var terms = ["\u22121.8"];
      if (blocked) { logit += 1.6; terms.push("+ 1.6"); }
      if (safe) { logit += 1.2; terms.push("+ 1.2"); }
      if (idle) {
        logit += 0.8;
        terms.push("+ 0.8");
      } else {
        logit -= 1.4;
        terms.push("\u2212 1.4");
      }
      if (waited) { logit += 0.5; terms.push("+ 0.5"); }

      if (idleWt) idleWt.textContent = idle ? "+0.8" : "\u22121.4";

      var prob = 1.0 / (1.0 + Math.exp(-logit));
      var suggest = prob >= 0.55;
      var pctText = (prob * 100).toFixed(1) + "%";
      var logitText = (logit >= 0 ? "+" : "\u2212") + Math.abs(logit).toFixed(1);

      if (pctEl) pctEl.textContent = pctText;
      if (verdictEl) {
        verdictEl.textContent = suggest ? "Let them go first." : "No suggestion.";
        verdictEl.className = "loop-verdict " + (suggest ? "is-yield" : "is-fallback");
      }
      if (barEl) {
        barEl.setAttribute("width", String(Math.max(4, Math.round(prob * 560))));
        barEl.setAttribute("fill", suggest ? "#1f3fe6" : "#ff3d1c");
      }
      if (mathEl) {
        mathEl.textContent = terms.join(" ") + " = " + logitText;
      }
      if (explainEl) {
        explainEl.textContent = suggest
          ? "It’s over the line, so it makes the suggestion. Nectere’s own rules still decide."
          : "It’s under the line, so it keeps quiet and Nectere’s own rules carry on.";
      }
    }

    [swBlocked, swSafe, swIdle, swWait].forEach(function (el) {
      el.addEventListener("change", update);
    });
    update();
  }

  function initWorkbench() {
    var wbTabs = document.querySelectorAll("[data-wb-tab]");
    var wbPanels = document.querySelectorAll("[data-wb-panel]");
    if (!wbTabs.length) return;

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
      if (tempVal) tempVal.textContent = T.toFixed(1);

      var probs;
      var usedTeacher = false;
      if (mode === "verified") {
        probs = softmax(LOGITS, T, VOTES_VERIFIED);
        usedTeacher = true;
      } else if (mode === "unseen") {
        probs = softmax(LOGITS, 1.0, null);
      } else {
        probs = softmax(LOGITS, 1.0, null);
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
        statusEl.textContent = usedTeacher
          ? "It uses the memory. C worked thirteen times out of sixteen, so the answer moves from A to " + syms[maxIdx] + ". Nothing inside the model changed."
          : mode === "unseen"
            ? "The memory has nothing about this case. It goes with its own hunch: " + syms[maxIdx] + "."
            : "The message doesn’t match its check, so the memory is thrown away. It goes with its own hunch: " + syms[maxIdx] + ".";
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
    if (!btns.length) return;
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
    initLoopCalc();
    initWorkbench();
    initLabFilter();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", boot);
  } else {
    boot();
  }
})();

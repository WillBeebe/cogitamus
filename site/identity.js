/* Cogitamus interactive primer: Pass a lesson (cut-paper teacher and frozen listener).
 * Strict CSP compatible: zero eval, zero inline event handlers, zero inline style attributes.
 */
(function () {
  "use strict";

  var SLUG = "cogitamus";
  var NAME = "Cogitamus";
  var WORLD_TITLE = "The lesson press";
  var DESCRIPTION = "Cut-paper teacher and frozen listener passing four signed lessons.";
  var DISCLOSURE = "This is a drawing, not a live run. The scores come from the saved results.";
  var INITIAL = 2;
  var OPPOSITE = 4;

  var RE = "#ff3d1c";
  var BL = "#1f3fe6";
  var YE = "#ffc60a";
  var PK = "#ffd3dc";
  var K = "#15131f";
  var WH = "#ffffff";

  function head(x, y, s, col, flip) {
    var sx = flip ? -s : s;
    return (
      '<g transform="translate(' + x + " " + y + ") scale(" + sx + " " + s + ')">' +
      '<path d="M-70 150V70C-128 40 -132 -92 -34 -122C54 -148 96 -92 96 -46L132 12L98 22V62C98 84 78 90 48 84V150Z" fill="' + col + '"/>' +
      '<circle cx="46" cy="-34" r="25" fill="' + WH + '"/>' +
      '<circle cx="54" cy="-34" r="12" fill="' + K + '"/>' +
      '<path d="M62 46H98" fill="none" stroke="' + K + '" stroke-width="7" stroke-linecap="round"/>' +
      '<path d="M-80 -36a30 30 0 1 1 36 30" fill="none" stroke="' + YE + '" stroke-width="13" stroke-linecap="round"/>' +
      "</g>"
    );
  }

  function renderArt(v) {
    var d = '<rect x="0" y="0" width="800" height="460" fill="' + WH + '"/>';
    d += head(145, 224, 1.08, RE, false);
    d += head(655, 224, 1.08, BL, true);

    var tilts = [-6, 4, -3, 6];
    for (var j = 0; j < 4; j++) {
      var on = j < v;
      var cx = 310 + j * 60;
      var cy = 228 + (j % 2 ? 12 : -10);
      var fill = on ? (j % 2 ? PK : YE) : WH;
      var stroke = on ? K : "#b8b3c9";
      d +=
        '<g transform="rotate(' + tilts[j] + " " + cx + " " + cy + ')">' +
        '<rect x="' + (cx - 24) + '" y="' + (cy - 30) + '" width="48" height="60" rx="6" fill="' + fill + '" stroke="' + stroke + '" stroke-width="2.5"/>' +
        '<text x="' + cx + '" y="' + (cy + 12) + '" text-anchor="middle" font-size="30" class="d" fill="' + (on ? K : "#8c86a3") + '">' + (j + 1) + "</text>" +
        "</g>";
    }

    for (var m = 0; m < 4; m++) {
      var dotOn = m < v;
      d += '<circle cx="' + (355 + m * 30) + '" cy="340" r="7" fill="' + (dotOn ? BL : WH) + '" stroke="' + BL + '" stroke-width="2.5"/>';
    }

    var label = v === 5 ? "The plain rule got 1,152 too" : "2,459 numbers inside it. None of them moved.";
    d += '<text x="400" y="428" text-anchor="middle" font-size="26" font-weight="600" fill="' + K + '">' + label + "</text>";

    if (v === 5) {
      d +=
        '<g transform="rotate(-7 400 112)">' +
        '<rect x="292" y="74" width="216" height="72" rx="10" fill="' + YE + '" stroke="' + K + '" stroke-width="3"/>' +
        '<text x="400" y="122" text-anchor="middle" font-size="38" class="d" fill="' + K + '">It’s a tie</text>' +
        "</g>";
    }

    return (
      '<svg xmlns="http://www.w3.org/2000/svg" class="cid-art" role="img" aria-label="' + NAME + ": " + WORLD_TITLE + '" viewBox="0 0 800 460" width="800" height="460">' +
      "<title>" + NAME + " / " + WORLD_TITLE + "</title>" +
      "<desc>" + DESCRIPTION + "</desc>" +
      d +
      "</svg>"
    );
  }

  function mount(hostEl) {
    if (!hostEl || hostEl.dataset.cidMounted === "true") return null;
    hostEl.dataset.cidMounted = "true";
    var state = INITIAL;

    hostEl.textContent = "";
    var stageEl = document.createElement("div");
    stageEl.className = "cid-stage";
    stageEl.setAttribute("data-cid-stage", SLUG);

    var controlsEl = document.createElement("div");
    controlsEl.className = "cid-controls";
    controlsEl.setAttribute("data-cid-controls", SLUG);

    var replyEl = document.createElement("p");
    replyEl.className = "cid-reply";
    replyEl.setAttribute("data-cid-reply", SLUG);
    replyEl.setAttribute("aria-live", "polite");

    var discEl = document.createElement("p");
    discEl.className = "cid-disclosure";
    discEl.textContent = DISCLOSURE;

    hostEl.appendChild(stageEl);
    hostEl.appendChild(controlsEl);
    hostEl.appendChild(replyEl);
    hostEl.appendChild(discEl);

    function computeState(v) {
      var buttons = [];
      function addBtn(label, nextV, strong) {
        buttons.push([label, function () { set(nextV); }, Boolean(strong)]);
      }
      var nextLabel = v < 4 ? ("Pass lesson " + (v + 1)) : (v === 4 ? "Now try the plain rule" : "Start again");
      addBtn(nextLabel, v < 5 ? v + 1 : 0, true);
      
      var txt = v === 0
        ? "No lessons yet. It gets about one answer in three: 384 of 1,152."
        : v === 4
          ? "All four lessons, and nothing inside it changed. Now it gets 1,152 of 1,152."
          : v === 5
            ? "A plain rule reads the same four lessons and gets 1,152 too. So what exactly did the lessons teach?"
            : (v === 1 ? "One lesson passed." : v === 2 ? "Two lessons passed. That’s one teacher’s half." : "Three lessons passed. One to go.");
      return { txt: txt, buttons: buttons };
    }

    function render() {
      var info = computeState(state);
      stageEl.innerHTML = renderArt(state);
      replyEl.textContent = info.txt;

      var prevFocus = Array.prototype.indexOf.call(controlsEl.children, document.activeElement);
      controlsEl.textContent = "";

      info.buttons.forEach(function (item) {
        var btn = document.createElement("button");
        btn.type = "button";
        btn.className = "cid-btn" + (item[2] ? " cid-btn-strong" : "");
        btn.textContent = item[0];
        btn.addEventListener("click", item[1]);
        controlsEl.appendChild(btn);
      });

      if (state > 0 && state < 5) {
        var rst = document.createElement("button");
        rst.type = "button";
        rst.className = "cid-btn";
        rst.setAttribute("data-cid-reset", "true");
        rst.textContent = "Start over";
        rst.addEventListener("click", function () { set(0); });
        controlsEl.appendChild(rst);
      }

      if (prevFocus >= 0 && controlsEl.children[prevFocus]) {
        controlsEl.children[prevFocus].focus({ preventScroll: true });
      }

      hostEl.dispatchEvent(new CustomEvent("catena:identity-state", {
        bubbles: true,
        detail: { slug: SLUG, state: state, reply: info.txt }
      }));
    }

    function set(nextV) {
      state = nextV;
      render();
    }

    stageEl.addEventListener("click", function () {
      set((state + 1) % 6);
    });

    render();
    return {
      getState: function () { return state; },
      setState: function (v) { set(v); },
      reset: function () { set(INITIAL); }
    };
  }

  function boot() {
    var hosts = document.querySelectorAll('[data-cid-mount="' + SLUG + '"], #cid-' + SLUG + '-mount');
    for (var j = 0; j < hosts.length; j++) mount(hosts[j]);
  }

  window.CatenaIdentity = window.CatenaIdentity || {};
  window.CatenaIdentity[SLUG] = {
    slug: SLUG,
    name: NAME,
    initial: INITIAL,
    opposite: OPPOSITE,
    mount: mount,
    renderArt: renderArt
  };

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", boot);
  } else {
    boot();
  }
})();

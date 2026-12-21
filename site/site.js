(() => {
  "use strict";
  const select = selector => document.querySelector(selector);
  const studyScope = select('article[aria-labelledby="headline"]') || document;
  const q = selector => studyScope.querySelector(selector);
  const tabs = [...document.querySelectorAll('header nav[aria-label="Experiments"] a')];
  const phases = [...document.querySelectorAll(".phases button")];
  const marks = [...document.querySelectorAll("#dots > g")];
  const scores = JSON.parse(select("figure").dataset.scores);
  const format = new Intl.NumberFormat("en-US");
  const percent = new Intl.NumberFormat("en-US", {style: "percent", maximumFractionDigits: 1});
  const studies = [
    {
      name: "Cogitamus",
      label: "Collective cognition",
      headline: ["Four messages.", "Same weights."],
      lead: q(".lead").textContent,
      labels: ["Before", "Taught", "Reset"],
      findings: [
        "Without examples, the listener got one in three decisions right on the synthetic routing task.",
        select("#finding").textContent,
        "Clearing the four examples brought accuracy back to 33.3%. The listener needed those examples in memory to answer the questions."
      ],
      control: select("#control").textContent
    },
    {
      name: "Cogito",
      label: "Cogito / Individual cognition",
      headline: ["One question.", "Three patches."],
      lead: "Does the retry limit include the first attempt? Cogito gets one question before choosing a patch. The reply determines which fix will work.",
      labels: ["Silent", "Answered", "Swapped"],
      findings: [
        "Without a reply, the same patch goes to both projects. Only one of each pair passes its hidden tests.",
        "With a reply, the 25-parameter scorer picks a passing patch in all 2,048 synthetic retry and permission cases.",
        "Exchange the replies between paired projects and every selected patch fails its hidden tests."
      ],
      control: "A fixed rule tied the scorer. Both could use a clue we built into the candidate behavior to identify the useful question."
    }
  ];

  function render(page, phase) {
    const study = studies[page];
    const count = scores[page][phase];
    const total = Number(marks[page].dataset.total);
    document.title = study.name + " — " + study.headline.join(" ");
    q(".eyebrow").textContent = study.label;
    q("#headline").replaceChildren(study.headline[0], document.createElement("br"), study.headline[1]);
    q(".lead").textContent = study.lead;
    select(".volume span").textContent = page ? "02" : "01";
    select("#finding").textContent = study.findings[phase];
    select("#control").textContent = study.control;
    tabs.forEach((tab, index) => {
      if (index === page) tab.setAttribute("aria-current", "page");
      else tab.removeAttribute("aria-current");
    });
    phases.forEach((button, index) => {
      button.setAttribute("aria-pressed", String(index === phase));
      button.lastChild.textContent = study.labels[index];
    });
    marks.forEach((group, index) => group.setAttribute("display", index === page ? "inline" : "none"));
    const [first, rest] = marks[page].children;
    first.classList.toggle("correct", count >= Number(marks[page].dataset.low));
    rest.classList.toggle("correct", count === total);
    q("figcaption strong").textContent = percent.format(count / total);
    q("figcaption span").textContent = format.format(count) + " / " + format.format(total);
  }

  let active = 0;
  function route() {
    const [id, condition] = location.hash.slice(1).split("/");
    if (id === "notes" || ["teaching", "patch", "replicate"].includes(id)) {
      if (id !== "notes") document.getElementById(id).open = true;
      return;
    }
    active = Number(id === "cogito");
    const index = studies[active].labels.findIndex(name => name.toLowerCase() === condition);
    render(active, index < 0 ? 1 : index);
    if (id === "cogito" || id === "collective") {
      const target = select("main header");
      if (target && target.scrollIntoView) target.scrollIntoView();
    }
  }
  phases.forEach((button, index) => {
    button.addEventListener("click", () => {
      const suffix = index === 1 ? "" : "/" + studies[active].labels[index].toLowerCase();
      history.replaceState(null, "", tabs[active].hash + suffix);
      render(active, index);
    });
  });
  window.addEventListener("hashchange", route);
  route();
  select(".phases").hidden = false;
})();

(function () {
  "use strict";
  var nav = document.getElementById("toc");
  if (!nav) return;
  var list = nav.querySelector("ul");

  // Headings from the content column only, so the rail never lists itself.
  var scope = document.querySelector("[data-toc-scope]") || document;
  var heads = Array.prototype.slice.call(scope.querySelectorAll("h2, h3"))
                   .filter(function (h) { return !h.closest(".toc"); });

  // Threshold: more than two sections, OR longer than one
  // screen. A two-section page that fits on screen does not need a rail, and a
  // rail on a short page is furniture.
  var longer = document.documentElement.scrollHeight > window.innerHeight * 1.25;
  if (heads.length < 3 && !(heads.length >= 2 && longer)) return;

  function slug(t) {
    return t.toLowerCase().trim().replace(/[^\w\s-]/g, "").replace(/\s+/g, "-").slice(0, 60);
  }

  var seen = {};
  heads.forEach(function (h) {
    if (!h.id) {
      var base = slug(h.textContent) || "section";
      seen[base] = (seen[base] || 0) + 1;
      h.id = seen[base] > 1 ? base + "-" + seen[base] : base;
    }
    var li = document.createElement("li");
    var a = document.createElement("a");
    a.href = "#" + h.id;
    a.textContent = h.textContent.trim();
    a.setAttribute("data-depth", h.tagName === "H3" ? "3" : "2");
    li.appendChild(a);
    list.appendChild(li);
  });

  nav.setAttribute("data-shown", "");

  var links = {};
  Array.prototype.forEach.call(list.querySelectorAll("a"), function (a) {
    links[a.getAttribute("href").slice(1)] = a;
  });

  function markOnly(id) {
    for (var k in links) links[k].removeAttribute("aria-current");
    if (links[id]) links[id].setAttribute("aria-current", "true");
  }

  // Mark what is being READ, not what was last clicked: the topmost heading
  // that has passed the top of the viewport. A plain "is it visible" test
  // marks whichever section entered last, which on a fast scroll is the wrong
  // one and on a short final section is never the right one.
  function current() {
    var best = heads[0], i;
    for (i = 0; i < heads.length; i++) {
      if (heads[i].getBoundingClientRect().top <= 96) best = heads[i];
      else break;
    }
    // At the very bottom, the last section is the one you are in even if its
    // heading never crossed the line.
    if (window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 4) {
      best = heads[heads.length - 1];
    }
    return best && best.id;
  }

  var ticking = false;
  function onScroll() {
    if (ticking) return;
    ticking = true;
    window.requestAnimationFrame(function () { markOnly(current()); ticking = false; });
  }

  window.addEventListener("scroll", onScroll, { passive: true });
  window.addEventListener("resize", onScroll, { passive: true });
  markOnly(current());
}());

// On a narrow screen the contents list starts folded.
{
  const d = document.querySelector(".toc details");
  if (d && innerWidth < 960) d.open = false;
}


// The menu scrolls sideways on a phone; start it at the current page.
{
  const nav = document.querySelector(".site"), here = nav.querySelector("[aria-current]");
  if (here) nav.scrollLeft = here.offsetLeft - nav.offsetLeft - (nav.clientWidth - here.clientWidth) / 2;
}

// The version becomes a menu of them all. Without the list, as when the site is
// built on its own to look at, it stays as it is.
(async () => {
  const box = document.querySelector(".version"), here = box.dataset.version;
  const path = location.pathname.split("/"), page = path.pop() || "index.html";
  // The newest is at the top of the site, and each has a folder too.
  const top = path.pop() === here ? "../" : "./";
  let all;
  try {
    const got = await fetch(top + "versions.json");
    if (!got.ok) return;
    all = await got.json();
  } catch { return; }
  const newest = all.find(v => v.pages);
  if (!all.some(v => v.version === here)) return;
  const menu = document.createElement("select");
  menu.setAttribute("aria-label", "Version of Screen Cam");
  for (const v of all) {
    const note = v === newest ? " (latest)" : v.url ? " (README)" : "";
    menu.add(new Option(v.version + note, v.version, false, v.version === here));
  }
  menu.addEventListener("change", () => {
    const v = all[menu.selectedIndex];
    location.href = v.url || top + (v === newest ? "" : v.version + "/") + (v.pages.includes(page) ? page : "index.html");
  });
  // Back shows this page as it was left, with the other version chosen.
  addEventListener("pageshow", () => { menu.value = here; });
  box.replaceChildren(menu);
})();

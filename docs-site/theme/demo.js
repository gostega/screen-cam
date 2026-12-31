// The editor to try. The editor itself is Go, the same code as in the app
// (cmd/webdemo). This draws what it returns, and passes on the mouse, touch
// and keys.
(async () => {
  "use strict";
  const root = document.getElementById("demo");
  const $ = s => root.querySelector(s);
  const app = $("#demo-app"), stage = $(".stage"), screen = $(".stage canvas"), input = $(".stage input");
  const bar = $(".bar"), status = $(".status"), lamp = $(".lamp"), call = $(".call canvas"), restart = $(".restart");

  let ed;
  try {
    const go = new Go();
    const load = fetch("editor.wasm");
    let wasm;
    try {
      wasm = await WebAssembly.instantiateStreaming(load, go.importObject);
    } catch { // a server that calls it something other than application/wasm
      wasm = await WebAssembly.instantiate(await (await fetch("editor.wasm")).arrayBuffer(), go.importObject);
    }
    go.run(wasm.instance);
    ed = window.screenCamDemo;
  } catch (e) {
    console.error(e);
    $(".wait").textContent = "The editor could not load. Reload the page to try again.";
    return;
  }

  const paint = (canvas, p) => {
    if (canvas.width !== p.w || canvas.height !== p.h) { canvas.width = p.w; canvas.height = p.h; }
    canvas.getContext("2d").putImageData(new ImageData(p.px, p.w, p.h), 0, 0);
  };

  // ---- drawing ----

  const names = {}; // a button's element, by command
  let shape = "";   // which buttons are on the bar
  let tapped = -1e9; // when a finger last pressed one

  const button = (text, act) => {
    const b = document.createElement("button");
    b.type = "button";
    if (text) { b.textContent = text; b.className = "words"; }
    b.onclick = e => {
      if (e.detail && e.timeStamp - tapped < 500) return; // the same tap again
      act();
      draw();
    };
    // Just after a drag a browser can take a tap as one to stop the page
    // scrolling, and send no click. So a finger counts when it lifts.
    b.onpointerup = e => {
      const r = b.getBoundingClientRect();
      if (e.pointerType !== "touch" || e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) return;
      tapped = e.timeStamp;
      act();
      draw();
    };
    return b;
  };

  // Each button is a piece of the app's toolbar, so that it can wrap on a phone
  // and a screen reader can name it.
  function drawBar(s) {
    const now = s.open ? s.buttons.map(b => b.cmd).join() : "closed " + s.live;
    if (now !== shape) {
      shape = now;
      const had = app.contains(document.activeElement);
      bar.replaceChildren();
      bar.toggleAttribute("data-closed", !s.open);
      if (!s.open) {
        bar.append(button("Annotate", () => { ed.annotate(); screen.focus({preventScroll: true}); }),
                   button(s.live ? "Stop the feed" : "Start the feed", ed.toggleFeed));
        if (had || document.activeElement === document.body && focused) bar.firstChild.focus({preventScroll: true});
        return;
      }
      for (const b of s.buttons) {
        const e = names[b.cmd] = button("", () => { ed.button(b.cmd); });
        const c = document.createElement("canvas");
        c.width = b.w; c.height = b.h;
        e.append(c);
        e.onpointerenter = ev => { if (ev.pointerType === "mouse") { ed.hover(b.cmd); draw(); } };
        e.onpointerleave = () => { ed.hover(0); draw(); };
        if (!bar.children[b.group]) bar.append(document.createElement("div"));
        bar.children[b.group].append(e);
      }
    }
    if (!s.open) return;
    const whole = new ImageData(s.bar.px, s.bar.w, s.bar.h);
    for (const b of s.buttons) {
      const e = names[b.cmd];
      e.firstChild.getContext("2d").putImageData(whole, -b.x, -b.y, b.x, b.y, b.w, b.h);
      if (e.getAttribute("aria-label") !== b.name) e.setAttribute("aria-label", b.name);
      if (b.group < 2 || b.name.includes("feed")) e.setAttribute("aria-pressed", b.on);
    }
  }

  let asked = false;
  function draw() { // at most once a frame
    if (asked) return;
    asked = true;
    requestAnimationFrame(() => { asked = false; drawNow(); });
  }

  function drawNow() {
    const s = ed.state();
    paint(screen, s.view);
    if (s.call) drawCall(s.call);
    drawBar(s);
    if (status.textContent !== s.status) status.textContent = s.status;
    if (lamp.dataset.feed !== s.feed) { lamp.dataset.feed = s.feed; lamp.lastChild.textContent = s.feed; }
    call.setAttribute("aria-label", "What a call sees: " + s.feed);
    stage.toggleAttribute("data-closed", !s.open);
    stage.dataset.tool = {1: "select", 5: "text"}[s.tool] || "";
    if (!s.typing && !input.disabled) endTyping();
    return s;
  }

  // The camera is always 1280 by 720, with black round a picture of another shape.
  const part = document.createElement("canvas");
  function drawCall(p) {
    paint(part, p);
    const c = call.getContext("2d"), k = Math.min(call.width / p.w, call.height / p.h);
    c.fillStyle = "#000";
    c.fillRect(0, 0, call.width, call.height);
    c.drawImage(part, (call.width - p.w * k) / 2, (call.height - p.h * k) / 2, p.w * k, p.h * k);
  }

  // ---- mouse and touch ----

  let focused = false, held = null;
  app.addEventListener("focusin", () => { focused = true; });
  document.addEventListener("pointerdown", e => { if (!app.contains(e.target)) focused = false; });
  const at = e => {
    const r = screen.getBoundingClientRect();
    return [Math.round((e.clientX - r.left) * screen.width / r.width), Math.round((e.clientY - r.top) * screen.height / r.height)];
  };
  screen.onpointerdown = e => {
    if (e.button !== 0 || held !== null || shape.startsWith("closed")) return;
    e.preventDefault();
    held = e.pointerId;
    screen.setPointerCapture(held);
    if (document.activeElement !== screen) screen.focus({preventScroll: true});
    ed.press(...at(e));
    draw();
  };
  screen.onpointermove = e => { if (e.pointerId === held) { ed.move(...at(e), e.shiftKey); draw(); } };
  const up = e => {
    if (e.pointerId !== held) return;
    held = null;
    ed.release(...at(e), e.shiftKey);
    if (drawNow().typing) startTyping(e); // now, or a phone won't show its keyboard
  };
  screen.onpointerup = up;
  screen.onpointercancel = up;

  // ---- keys: only while the demo has the focus, and only the editor's own ----

  const tools = "vabctnphlx";
  app.addEventListener("keydown", e => {
    if (e.isComposing || shape.startsWith("closed")) return;
    const typing = e.target === input, ctrl = e.ctrlKey || e.metaKey, k = e.key;
    if (e.altKey) return;
    if (typing) {
      if (k !== "Enter" && k !== "Escape") return; // the text box has the rest
    } else if (ctrl) {
      if (!"cszy".includes(k.toLowerCase())) return;
    } else if (k === "Enter") {
      if (e.target !== screen) return; // it presses the button
    } else if (!["Escape", "Backspace", "Delete"].includes(k) && !(k.length === 1 && tools.includes(k.toLowerCase()))) {
      return;
    }
    e.preventDefault();
    ed.key(k, ctrl, e.shiftKey);
    draw();
  });

  // Text goes through a text box, unseen where the text is, so that a phone's
  // keyboard and an input method work.
  let typed = [];
  function startTyping(e) {
    const r = stage.getBoundingClientRect();
    input.disabled = false;
    input.value = "";
    typed = [];
    input.style.left = Math.min(e.clientX - r.left, r.width - 10) + "px";
    input.style.top = Math.min(e.clientY - r.top - 12, r.height - 30) + "px";
    input.focus({preventScroll: true});
  }
  function endTyping() {
    const had = document.activeElement === input;
    input.disabled = true;
    if (had || document.activeElement === document.body) screen.focus({preventScroll: true});
  }
  input.oninput = () => {
    const now = [...input.value];
    let same = 0;
    while (same < now.length && now[same] === typed[same]) same++;
    for (let i = typed.length; i > same; i--) ed.key("Backspace", false, false);
    for (const c of now.slice(same)) ed.key(c, false, false);
    typed = now;
    draw();
  };

  restart.onclick = () => { ed.restart(); shape = ""; draw(); };

  drawNow();
  $(".stage img").remove();
  $(".wait").remove();
  screen.hidden = false;
  restart.disabled = false;
})();

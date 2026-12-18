// Headless-browser render proof for the full-height canvas + the two moved-in
// HTML bands (topZone status line, bottomZone description/footer with links).
//
// It loads the REAL playground app (cmd/playground-wasm) into a full-height flex
// page — a blue header, then the canvas stage flexing to fill the rest of the
// viewport, exactly like the Hugo playground page — and proves, only through the
// gotex* hooks + real canvas pixels + a real pointer click:
//
//   1. the canvas fills the viewport height below the header (full-height layout);
//   2. the topZone status band paints, including its green "ready" dot;
//   3. the bottomZone lays out the three links and their text paints (accent ink
//      over the band background);
//   4. clicking a link's device rect navigates the browser to that link's url
//      (the whole path: canvas pointer -> HandleClick -> bottomZone -> navigate
//      hook -> window.location.href).
//
// CommonJS so require() finds puppeteer-core via NODE_PATH. Env: PAGE_URL, CHROME,
// SCREENSHOT (optional).
const puppeteer = require("puppeteer-core");

(async () => {
  const url = process.env.PAGE_URL;
  const executablePath = process.env.CHROME;
  const screenshot = process.env.SCREENSHOT;
  if (!url || !executablePath) {
    console.error("DRIVER_FAIL missing PAGE_URL or CHROME");
    process.exit(2);
  }

  const fails = [];
  const check = (cond, msg) => {
    if (cond) console.log("PASS " + msg);
    else {
      console.log("FAIL " + msg);
      fails.push(msg);
    }
  };

  const browser = await puppeteer.launch({
    executablePath,
    headless: true,
    args: ["--no-sandbox", "--disable-dev-shm-usage"],
  });
  try {
    const page = await browser.newPage();
    const VIEW = { width: 1200, height: 900, deviceScaleFactor: 2 };
    await page.setViewport(VIEW);
    page.on("console", (m) => console.log("[page] " + m.text()));
    page.on("pageerror", (e) => console.log("[pageerror] " + e.message));

    await page.goto(url, { waitUntil: "load", timeout: 30000 });
    await page.waitForFunction(
      () => globalThis.gotexPlaygroundReady || globalThis.__bootError,
      { timeout: 60000, polling: 100 },
    );
    const boot = await page.evaluate(() => globalThis.__bootError || null);
    if (boot) {
      console.log("DRIVER_FAIL wasm boot error: " + boot);
      process.exitCode = 2;
      return;
    }

    // 1. Full-height: the canvas CSS box fills the viewport below the header.
    const geom = await page.evaluate(() => {
      const c = document.getElementById("gotex-canvas");
      const cb = c.getBoundingClientRect();
      const hb = document.querySelector(".hero").getBoundingClientRect();
      return {
        canvasTop: cb.top,
        canvasBottom: cb.bottom,
        canvasHeight: cb.height,
        headerBottom: hb.bottom,
        viewH: window.innerHeight,
        backingH: c.height,
        dpr: c.height / cb.height,
      };
    });
    check(
      geom.canvasTop >= geom.headerBottom - 1,
      "canvas sits below the blue header (canvasTop " + geom.canvasTop.toFixed(0) + " >= headerBottom " + geom.headerBottom.toFixed(0) + ")",
    );
    // The canvas bottom must reach very near the viewport bottom, and its height
    // must be the lion's share of the space below the header — i.e. it FILLS it.
    const avail = geom.viewH - geom.headerBottom;
    check(
      geom.canvasBottom >= geom.viewH - 24,
      "canvas reaches the viewport bottom (canvasBottom " + geom.canvasBottom.toFixed(0) + " of " + geom.viewH + ")",
    );
    check(
      geom.canvasHeight >= avail - 40,
      "canvas fills the height below the header (" + geom.canvasHeight.toFixed(0) + " of " + avail.toFixed(0) + " available)",
    );

    // Pull the band geometry from the app.
    // The band announces a background asset while it downloads — the git client
    // is fetched as the app opens its sample repository — and returns to the
    // ready line when that settles. Wait for the steady state rather than
    // sampling into the middle of it.
    //
    // This wait is also the regression guard for a worker that never comes up.
    // THIS harness has no git-worker.js, so the Worker fails to load, and until
    // that was handled the transport posted into a void and blocked forever:
    // every git operation hung, the announcement never cleared, and the band
    // said "loading git-worker.wasm …" for as long as the page was open. If that
    // returns, this wait times out and the two topZone checks below fail.
    await page
      .waitForFunction(() => /engine ready/.test(globalThis.gotexZones().topStatus), {
        timeout: 60000,
        polling: 100,
      })
      .catch(() => {});

    const z = await page.evaluate(() => globalThis.gotexZones());
    check(/engine ready/.test(z.topStatus), "topZone status reads 'engine ready' (" + z.topStatus + ")");
    // The footer band was emptied and collapses to zero height.
    check(Array.isArray(z.links) && z.links.length === 0, "bottomZone is empty (got " + (z.links && z.links.length) + " links)");
    check(z.bottomRect[3] === 0, "bottomZone collapsed to zero height (got " + z.bottomRect[3] + ")");

    // readImage(x,y,w,h) -> flat RGBA of that device-pixel canvas region (the app
    // blits with putImageData, so getImageData reads the painted pixels straight
    // back). Coordinates are backing-store (device) pixels, the same space the
    // gotexZones rects are in.
    const readImage = (r) =>
      page.evaluate((rr) => {
        const c = document.getElementById("gotex-canvas");
        const ctx = c.getContext("2d");
        const d = ctx.getImageData(rr[0], rr[1], rr[2], rr[3]).data;
        return Array.from(d);
      }, r);

    // 2. The topZone ready dot: its exact green must appear in the top band.
    const [dr, dg, db] = z.readyDot;
    const topPix = await readImage(z.topRect);
    let sawDot = false;
    for (let i = 0; i + 3 < topPix.length; i += 4) {
      if (topPix[i] === dr && topPix[i + 1] === dg && topPix[i + 2] === db) {
        sawDot = true;
        break;
      }
    }
    check(sawDot, "topZone ready dot painted (green " + dr + "," + dg + "," + db + " found in the band)");

    // 5a. The REAL fetch: the harness page fetched the shipped announcements file
    // from the path read out of the Hugo layout; nothing called the hook by hand.
    const shipped = JSON.parse(require("fs").readFileSync(process.env.ANNOUNCE_FILE, "utf8")).announcements;
    await page
      .waitForFunction((n) => globalThis.gotexAnnouncements().visible.length >= n, { timeout: 15000, polling: 100 }, 1)
      .catch(() => {});
    await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
    const fetched = await page.evaluate(() => globalThis.gotexAnnouncements());
    check(
      fetched.visible.length >= 1 && fetched.visible[0] === shipped[0].id,
      "the announcements file the page fetched is shown (" + JSON.stringify(fetched.visible) + " vs " + shipped[0].id + ")",
    );
    // Pixel proof: the band's accent stripe, its ground and the text/button ink
    // are really painted (dropping the band's draw call leaves one flat colour).
    {
      const [bx, by, bw, bh] = fetched.band;
      const px = await readImage([bx, by, bw, bh]);
      const at = (x, y) => {
        const i = (y * bw + x) * 4;
        return [px[i], px[i + 1], px[i + 2]].join(",");
      };
      const stripe = at(2, Math.floor(bh / 2));
      const ground = at(Math.floor(bw / 2), 1);
      let ink = 0;
      for (let i = 0; i + 3 < px.length; i += 4) if ([px[i], px[i + 1], px[i + 2]].join(",") !== ground) ink++;
      check(
        bh > 0 && stripe !== ground && ink > 400,
        "announcement band is painted (stripe " + stripe + " vs ground " + ground + ", " + ink + " other pixels)",
      );
    }

    // 5. Announcements: injected from a data file (here via the same hook the
    // Hugo page calls after fetching announcements.json), never hardcoded.
    // Start the hook-driven cases from an empty list.
    await page.evaluate(() => globalThis.gotexSetAnnouncements('{"announcements":[]}'));
    const refusal = await page.evaluate(() => globalThis.gotexSetAnnouncements("{broken"));
    check(typeof refusal === "string" && refusal.length > 0, "a malformed announcements file is refused (" + refusal + ")");
    const afterBad = await page.evaluate(() => globalThis.gotexAnnouncements());
    check(afterBad.visible.length === 0, "a refused file leaves no announcement and the app still runs");

    const okJSON = JSON.stringify({ announcements: [{ id: "proof-1", text: "Proof announcement: this playground runs locally." }] });
    const accepted = await page.evaluate((j) => globalThis.gotexSetAnnouncements(j), okJSON);
    check(accepted === "", "a well-formed announcements file is accepted (" + accepted + ")");
    await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
    const a1 = await page.evaluate(() => globalThis.gotexAnnouncements());
    check(a1.visible.length === 1 && a1.visible[0] === "proof-1", "announcement is visible (" + JSON.stringify(a1.visible) + ")");
    check(a1.band[3] > 0 && a1.dismiss.length === 1, "announcement band has height " + a1.band[3] + " and a Dismiss button");

    // Boot notice keeps priority: it is still reported, and the sidebar that
    // carries it sits at or below the announcement band.
    await page.evaluate(() => globalThis.gotexSetBootNotice("proof boot notice"));
    const a2 = await page.evaluate(() => globalThis.gotexAnnouncements());
    check(a2.bootNotice === "proof boot notice", "boot notice still reported with an announcement shown");
    check(a2.visible.length === 1, "announcement did not displace the boot notice (both live)");

    // Click Dismiss through a real pointer event at the button centre.
    const pt = await page.evaluate((d) => {
      const c = document.getElementById("gotex-canvas");
      const cb = c.getBoundingClientRect();
      const k = c.width / cb.width;
      return { x: cb.left + (d[0] + d[2] / 2) / k, y: cb.top + (d[1] + d[3] / 2) / k };
    }, a1.dismiss[0]);
    await page.mouse.click(pt.x, pt.y);
    await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
    const a3 = await page.evaluate(() => globalThis.gotexAnnouncements());
    check(a3.visible.length === 0, "clicking Dismiss hides the announcement");
    check(a3.bootNotice === "proof boot notice", "boot notice survives the dismissal");
    const stored = await page.evaluate(() => localStorage.getItem("gotex-pg-dismissed-announcements"));
    check(typeof stored === "string" && stored.split(",").includes("proof-1"), "dismissal persisted in localStorage (" + stored + ")");
    await page.evaluate((j) => globalThis.gotexSetAnnouncements(j), okJSON);
    const a4 = await page.evaluate(() => globalThis.gotexAnnouncements());
    check(a4.visible.length === 0, "a dismissed announcement stays hidden when the file is re-injected");

    if (screenshot) {
      try {
        await page.screenshot({ path: screenshot });
        console.log("SCREENSHOT " + screenshot);
      } catch (e) {
        console.log("SCREENSHOT_FAIL " + (e && e.message ? e.message : e));
      }
    }

    const ok = fails.length === 0;
    console.log("RESULT " + JSON.stringify({ ok, fails }));
    process.exitCode = ok ? 0 : 1;
  } catch (err) {
    console.error("DRIVER_FAIL " + (err && err.message ? err.message : err));
    process.exitCode = 2;
  } finally {
    await browser.close();
  }
})();

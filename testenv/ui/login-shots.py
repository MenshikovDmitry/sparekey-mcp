"""Login page screenshots: desktop dark and light, phone, and a failed
password. TAG (env) prefixes the file names. Writes PNGs to /out."""
import os
from playwright.sync_api import sync_playwright
B = "http://127.0.0.1:8081"
T = os.environ.get("TAG") or "login"
with sync_playwright() as p:
    br = p.chromium.launch()
    for name, vp, scheme in [("desktop", {"width": 1280, "height": 800}, "dark"), ("light", {"width": 1280, "height": 800}, "light"),
                             ("phone", {"width": 390, "height": 844}, "dark")]:
        pg = br.new_page(viewport=vp, device_scale_factor=2, color_scheme=scheme)
        errs = []; pg.on("pageerror", lambda e: errs.append(str(e)))
        pg.goto(B); pg.wait_for_selector("#li-pw"); pg.wait_for_timeout(300)
        pg.screenshot(path=f"/out/{T}-{name}.png")
        if name == "desktop":
            u = pg.locator("#li-user")
            u.fill("admin"); pg.fill("#li-pw", "wrong-password"); pg.keyboard.press("Enter")
            pg.wait_for_timeout(800); pg.screenshot(path=f"/out/{T}-error.png")
        print(name, "page errors:", errs)
        pg.close()
    br.close()

"""Shoots just the sign-in card, to compare provider buttons. TAG names the file."""
import os
from playwright.sync_api import sync_playwright
with sync_playwright() as p:
    br = p.chromium.launch(); pg = br.new_page(viewport={"width": 700, "height": 800}, device_scale_factor=2)
    pg.goto("http://127.0.0.1:8081"); pg.wait_for_selector("a.sso"); pg.wait_for_timeout(300)
    print(os.environ["TAG"], pg.inner_text("a.sso"))
    pg.locator("a.sso").screenshot(path=f"/out/{os.environ['TAG']}.png")

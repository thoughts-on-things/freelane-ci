import { expect, test } from "@playwright/test";
import { busyFleet, serveFleet } from "./fleet";

test("now leads with what needs a person and its one action", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("1 needs you.");
  const needs = page.getByRole("region", { name: "needs you" });
  await expect(needs).toContainText("pool is full");
  await expect(page.getByRole("region", { name: "in progress" })).toContainText("my-org/web · e2e");

  await page.keyboard.press("m");
  await expect(page).toHaveURL(/\/machines$/);
});

test("machines shows each runner and the configuration that sets the pool", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/machines");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("2 of 2 busy. pool is full.");
  await expect(page.getByRole("region", { name: "runners", exact: true })).toContainText(
    "freelane-pool-a1b2c3d4",
  );
  const config = page.getByRole("region", { name: "configuration" });
  await expect(config).toContainText("FREELANE_MAX_RUNNERS");
  await expect(config).toContainText("FREELANE_RUNNER_NETWORK");
});

test("a job splits its time and links to its run on github", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/");
  await page.getByRole("button", { name: "[+] recent jobs" }).click();
  await page.getByRole("link", { name: /my-org\/web · lint/ }).click();

  await expect(page.getByRole("heading", { level: 1 })).toHaveText("failed after 3m 12s");
  const time = page.getByRole("region", { name: "time" });
  await expect(time).toContainText("waiting for a runner");
  await expect(page.getByRole("link", { name: "g open on github" })).toHaveAttribute(
    "href",
    "https://github.com/my-org/web/actions/runs/7000",
  );

  await page.keyboard.press("Escape");
  await expect(page).toHaveURL(/\/$/);
});

test("j and k walk the rows and enter opens one", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/");
  await expect(page.getByRole("region", { name: "in progress" })).toBeVisible();
  await page.keyboard.press("j");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/jobs\/13$/);
  await expect(page.getByRole("heading", { level: 1 })).toContainText("waiting for a runner");
});

test("the command palette finds a job by name", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await page.keyboard.press("ControlOrMeta+k");
  await page.getByRole("combobox", { name: "Command" }).fill("build image");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/jobs\/11$/);
});

test("says so when freelaned is unreachable", async ({ page }) => {
  await page.route("**/freelane.v1.FleetService/Watch", (route) => route.abort());
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("can't reach freelaned.");
});

import { expect, test } from "@playwright/test";
import { busyFleet, refuseSignIn, serveFleet, serveUnary, signIn } from "./fleet";

test("now leads with what needs a person and its one action", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("1 needs you.");
  const needs = page.getByRole("region", { name: "needs you" });
  await expect(needs).toContainText("linux is full");
  await expect(page.getByRole("region", { name: "pools" })).toContainText("arm64");
  await expect(page.getByRole("region", { name: "in progress" })).toContainText("my-org/web · e2e");

  await page.keyboard.press("m");
  await expect(page).toHaveURL(/\/machines$/);
});

test("machines shows pools, agents and runners", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/machines");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("2 of 4 busy. a pool is full.");
  const agents = page.getByRole("region", { name: "agents" });
  await expect(agents).toContainText("homelab");
  await expect(agents).toContainText("offline since");
  await expect(page.getByRole("region", { name: "runners", exact: true })).toContainText(
    "linux-a1b2c3d4",
  );
});

test("enrolling an agent shows its token once", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await signIn(page, true);
  await serveUnary(page, "AgentsService/CreateEnrollmentToken", {
    token: "flenroll_abc",
    expiresAt: new Date(Date.now() + 3600_000).toISOString(),
  });
  await page.goto("/machines");
  // Wait for the page itself: the "connecting" placeholder has a heading too.
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("2 of 4 busy. a pool is full.");
  // The key is bound once the session says this is an admin.
  await expect(page.getByRole("button", { name: /enroll agent/ })).toBeVisible();
  await page.keyboard.press("e");
  const dialog = page.getByRole("dialog", { name: "enroll an agent" });
  await dialog.getByLabel("name").fill("Bad Name");
  await dialog.getByRole("button", { name: "create token" }).click();
  await expect(dialog).toContainText("lowercase letters");
  await dialog.getByLabel("name").fill("rack-2");
  await dialog.getByRole("button", { name: "create token" }).click();
  await expect(dialog).toContainText("FREELANE_ENROLLMENT_TOKEN=flenroll_abc");
});

test("revoking an agent asks first", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await signIn(page, true);
  let revoked = "";
  await page.route("**/freelane.v1.AgentsService/RevokeAgent", (route) => {
    revoked = route.request().postData() ?? "";
    return route.fulfill({ status: 200, contentType: "application/json", body: "{}" });
  });
  await page.goto("/machines");
  await page.getByRole("button", { name: "revoke pi" }).click();
  const dialog = page.getByRole("dialog", { name: "revoke pi" });
  await dialog.getByRole("button", { name: "revoke", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(JSON.parse(revoked)).toEqual({ id: "a2" });
});

test("viewers see machines without the controls that change them", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await signIn(page, false);
  await page.goto("/machines");
  await expect(page.getByRole("banner")).toContainText("mona");
  await expect(page.getByRole("region", { name: "agents" })).toContainText("homelab");
  await expect(page.getByRole("button", { name: /enroll agent/ })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "revoke pi" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: /access/ })).toHaveCount(0);
});

test("admins read the audit log and can sign everyone out", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await signIn(page, true);
  await serveUnary(page, "AuditService/ListAuditEvents", {
    events: [
      {
        id: "2",
        at: new Date().toISOString(),
        actor: "stranger",
        action: "sign_in_refused",
        subject: "my-org",
        ip: "203.0.113.9",
      },
      {
        id: "1",
        at: "2026-12-01T09:00:00Z",
        actor: "octocat",
        action: "enrollment_token_created",
        subject: "rack-2",
      },
    ],
  });
  let signedOut = false;
  await page.route("**/freelane.v1.SessionService/SignOutEveryone", (route) => {
    signedOut = true;
    return route.fulfill({ status: 200, contentType: "application/json", body: "{}" });
  });
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("1 needs you.");
  await page.getByRole("link", { name: /access/ }).click();
  await expect(page).toHaveURL(/\/access$/);
  const log = page.getByRole("region", { name: "audit log" });
  await expect(log).toContainText("was refused, not in my-org from 203.0.113.9");
  await expect(log).toContainText("created an enrollment token for rack-2");
  await expect(log).toContainText("2026-12-01");

  await page.getByRole("button", { name: /sign out everyone/ }).click();
  const dialog = page.getByRole("dialog", { name: "sign out everyone" });
  await dialog.getByRole("button", { name: "sign out everyone" }).click();
  await expect.poll(() => signedOut).toBe(true);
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
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("1 needs you.");
  await page.keyboard.press("ControlOrMeta+k");
  await page.getByRole("combobox", { name: "Command" }).fill("build image");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/jobs\/11$/);
});

test("says so when the control plane is unreachable", async ({ page }) => {
  await page.route("**/freelane.v1.FleetService/Watch", (route) => route.abort());
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    "can't reach the control plane.",
  );
});

test("asks a signed-out viewer to sign in", async ({ page }) => {
  await refuseSignIn(page);
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("sign in to see the fleet.");
  await expect(page.getByRole("link", { name: "sign in" })).toHaveAttribute("href", "/auth/login");
});

test("a job that left the live fleet loads from history", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await serveUnary(page, "FleetService/GetJob", {
    job: {
      id: "3",
      pool: "linux",
      repository: "my-org/api",
      workflow: "ci.yml",
      name: "old",
      runId: "6000",
      queuedAt: "2026-12-01T09:00:00Z",
      assignedAt: "2026-12-01T09:00:02Z",
      startedAt: "2026-12-01T09:00:05Z",
      finishedAt: "2026-12-01T09:01:05Z",
      result: "succeeded",
    },
  });
  await page.goto("/jobs/3");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("passed in 1m 00s");
});

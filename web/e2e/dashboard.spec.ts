import { expect, test } from "@playwright/test";
import {
  busyFleet,
  firstRunFleet,
  refuseSignIn,
  serveFleet,
  serveUnary,
  signIn,
  workstationFleet,
} from "./fleet";

const job = (id: string, name: string, finishedAt: string) => ({
  id,
  pool: "linux",
  repository: "my-org/api",
  workflow: "ci.yml",
  name,
  runId: "6000",
  agentId: "a1",
  runner: `linux-${id}`,
  queuedAt: "2026-12-01T09:00:00Z",
  assignedAt: "2026-12-01T09:00:02Z",
  startedAt: "2026-12-01T09:00:05Z",
  finishedAt,
  result: "succeeded",
});

test.beforeEach(async ({ page }) => {
  await serveUnary(page, "FleetService/ListJobs", { jobs: [] });
});

test("now leads with the problem, its fix and the live flow", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    "A job has waited 41s for a machine",
  );
  const fix = page.getByRole("article", { name: "linux is at its limit of 2 jobs at once" });
  await expect(fix).toContainText("Raise max_runners for linux");
  await expect(fix.getByRole("link", { name: /my-org\/web · e2e/ })).toBeVisible();

  const flow = page.getByRole("region", { name: "Right now" });
  await expect(flow.getByRole("article", { name: "linux" })).toContainText("homelab");
  await expect(flow.getByRole("article", { name: "arm" })).toContainText(
    "No machine runs arm jobs",
  );
  const timeline = page.getByRole("region", { name: "Last 30 minutes" });
  await expect(timeline.getByRole("link", { name: /build image, running/ })).toBeVisible();

  await page.keyboard.press("g");
  await page.keyboard.press("m");
  await expect(page).toHaveURL(/\/machines$/);
});

test("the timeline reads older jobs from history", async ({ page }) => {
  await serveFleet(page, busyFleet());
  let asked: { activeSince?: string } = {};
  await page.route("**/freelane.v1.FleetService/ListJobs", (route) => {
    asked = JSON.parse(route.request().postData() ?? "{}");
    const finished = new Date(Date.now() - 3 * 3600_000).toISOString();
    return route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ jobs: [job("5", "nightly", finished)] }),
    });
  });
  await page.goto("/");
  const timeline = page.getByRole("region", { name: "Last 30 minutes" });
  await timeline.getByRole("button", { name: "6h" }).click();
  const range = page.getByRole("region", { name: "Last 6 hours" });
  await expect(range.getByRole("link", { name: /nightly, passed/ })).toBeVisible();
  expect(asked.activeSince).toBeTruthy();
});

test("a first run shows the setup steps left", async ({ page }) => {
  await serveFleet(page, firstRunFleet());
  await signIn(page, true);
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Let's run your first job");
  const steps = page.getByRole("list", { name: "Setup" });
  await expect(steps).toContainText("linux-arm64");
  await steps.getByRole("button", { name: "Add a machine" }).click();
  const sheet = page.getByRole("dialog", { name: "Add a machine" });
  await expect(sheet.getByRole("checkbox", { name: /linux-arm64/ })).toBeChecked();
});

test("machines shows labels, machines and their slots", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/machines");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("2 machines, 2 job slots");
  const labels = page.getByRole("region", { name: "Labels" });
  await expect(labels.getByRole("article", { name: "arm" })).toContainText(
    "No machine runs this label.",
  );
  const machines = page.getByRole("region", { name: "Machines" });
  await expect(machines.getByRole("article", { name: "pi" })).toContainText("Offline since");
  await expect(machines.getByRole("article", { name: "homelab" })).toContainText("linux-a1b2c3d4");
});

test("adding a machine writes its command and waits for it", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await signIn(page, true);
  let asked = "";
  await page.route("**/freelane.v1.AgentsService/CreateEnrollmentToken", (route) => {
    asked = route.request().postData() ?? "";
    return route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        token: "flenroll_abc",
        expiresAt: new Date(Date.now() + 3600_000).toISOString(),
        serverUrl: "https://agents.example.com",
        agentImage: "ghcr.io/my-org/freelane-agent:v1.2.0",
      }),
    });
  });
  await page.goto("/machines");
  await expect(page.getByRole("button", { name: "Add machine" })).toBeVisible();
  await page.keyboard.press("a");
  const sheet = page.getByRole("dialog", { name: "Add a machine" });
  await sheet.getByRole("checkbox", { name: /linux/ }).check();
  const name = sheet.getByRole("textbox", { name: "Name" });
  await name.fill("Bad Name");
  await sheet.getByRole("button", { name: "Create its command" }).click();
  await expect(sheet).toContainText("lowercase letters");

  await name.fill("rack-2");
  await sheet.getByRole("button", { name: "Create its command" }).click();
  await expect(sheet).toContainText("FREELANE_SERVER_URL=https://agents.example.com");
  await expect(sheet).toContainText("FREELANE_ENROLLMENT_TOKEN=flenroll_abc");
  await expect(sheet).toContainText("FREELANE_POOLS=linux");
  await expect(sheet).toContainText("ghcr.io/my-org/freelane-agent:v1.2.0");
  await expect(sheet).not.toContainText("Fill in");
  await expect(sheet).toContainText("Waiting for rack-2 to connect");
  expect(JSON.parse(asked)).toEqual({ name: "rack-2" });
});

test("removing a machine asks first", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await signIn(page, true);
  let revoked = "";
  await page.route("**/freelane.v1.AgentsService/RevokeAgent", (route) => {
    revoked = route.request().postData() ?? "";
    return route.fulfill({ status: 200, contentType: "application/json", body: "{}" });
  });
  await page.goto("/machines");
  await page.getByRole("button", { name: "Remove pi" }).click();
  const dialog = page.getByRole("dialog", { name: "Remove pi?" });
  await dialog.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(JSON.parse(revoked)).toEqual({ id: "a2" });
});

test("viewers see machines without the controls that change them", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await signIn(page, false);
  await page.goto("/machines");
  await expect(page.getByRole("banner")).toContainText("mona");
  await expect(page.getByRole("article", { name: "homelab" })).toBeVisible();
  await expect(page.getByRole("button", { name: /Add/ })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Remove pi" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Access" })).toHaveCount(0);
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
  await page.getByRole("link", { name: "Access" }).click();
  await expect(page).toHaveURL(/\/access$/);
  const log = page.getByRole("region", { name: "Activity" });
  await expect(log).toContainText("203.0.113.9");
  await expect(log).toContainText("1 refused today");
  await expect(log).toContainText("Created a one-time token for machine rack-2");
  await log.getByRole("button", { name: "Refused" }).click();
  await expect(log).not.toContainText("rack-2");
  await expect(log).toContainText("stranger");

  await page.getByRole("button", { name: "Sign everyone out…" }).click();
  const dialog = page.getByRole("dialog", { name: /Sign everyone out/ });
  await dialog.getByRole("button", { name: /Sign everyone out/ }).click();
  await expect.poll(() => signedOut).toBe(true);
});

test("a job shows where its time went and links to its run on GitHub", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/jobs/10");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Failed after 3m 12s");
  await expect(page.getByRole("main")).toContainText("the cause is in the job");
  const time = page.getByRole("region", { name: "Where the time went" });
  await expect(time).toContainText("Waiting for a machine");
  await expect(page.getByRole("link", { name: /Open on GitHub/ })).toHaveAttribute(
    "href",
    "https://github.com/my-org/web/actions/runs/7000",
  );
  await page.keyboard.press("Escape");
  await expect(page).toHaveURL(/\/$/);
});

test("j and k walk the rows and enter opens one", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/");
  await expect(page.getByRole("region", { name: "Right now" })).toBeVisible();
  await page.keyboard.press("j");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/jobs\/13$/);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Waiting for a free slot");
});

test("the command palette finds a job by name", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/");
  await expect(page.getByRole("region", { name: "Right now" })).toBeVisible();
  await page.keyboard.press("ControlOrMeta+k");
  await page.getByRole("combobox", { name: "Search or run a command" }).fill("build image");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/jobs\/11$/);
});

test("? lists the keyboard shortcuts", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/");
  await expect(page.getByRole("region", { name: "Right now" })).toBeVisible();
  await page.keyboard.press("?");
  await expect(page.getByRole("dialog", { name: "Keyboard shortcuts" })).toContainText("Next row");
});

test("says so when the control plane is unreachable", async ({ page }) => {
  await page.route("**/freelane.v1.FleetService/Watch", (route) => route.abort());
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Can't reach the control plane");
});

test("asks a signed-out viewer to sign in", async ({ page }) => {
  await refuseSignIn(page);
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Sign in to see your runners");
  await expect(page.getByRole("link", { name: /Sign in/ })).toHaveAttribute("href", "/auth/login");
});

test("a job that left the live fleet loads from history", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await serveUnary(page, "FleetService/GetJob", { job: job("3", "old", "2026-12-01T09:01:05Z") });
  await page.goto("/jobs/3");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Passed in 1m 00s");
});

test("inspect a machine and follow its running job from either fleet view", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/");
  const flow = page.getByRole("region", { name: "Right now" });
  const slots = flow.getByRole("region", { name: "Machine details" });
  await flow.getByRole("button", { name: "Inspect pi" }).click();
  await expect(slots).toContainText("Offline");
  await expect(slots.getByRole("link", { name: /build image/ })).toHaveCount(0);

  await flow.getByRole("button", { name: "List", exact: true }).click();
  await expect(flow.getByRole("button", { name: "Inspect pi" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await flow.getByRole("button", { name: "Inspect homelab" }).click();
  await flow.getByRole("button", { name: "Rack", exact: true }).click();
  await flow.getByRole("button", { name: "Expand slots" }).click();
  await slots.getByRole("link", { name: /build image/ }).click();
  await expect(page).toHaveURL(/\/jobs\/11$/);
});

test("expanded layers open the exact job occupying the slot", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/");
  await page.getByRole("button", { name: "Expand slots" }).click();
  await page.getByRole("link", { name: "homelab slot 2, my-org/api · test" }).press("Enter");
  await expect(page).toHaveURL(/\/jobs\/12$/);
});

test("follow a job to its machine and filter the inventory by label", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await page.goto("/jobs/11");
  await page.getByRole("link", { name: "homelab" }).click();
  const inventory = page.getByRole("region", { name: "Machines", exact: true });
  await expect(inventory.getByRole("article")).toHaveCount(1);
  await expect(inventory).toContainText("linux-a1b2c3d4");
  await page.getByRole("link", { name: "Show all machines" }).click();
  await expect(inventory.getByRole("article")).toHaveCount(2);
  await page
    .getByRole("region", { name: "Labels" })
    .getByRole("link", { name: "arm", exact: true })
    .click();
  await expect(inventory.getByRole("article")).toHaveCount(1);
  await expect(inventory).toContainText("pi");
});

test("setup uses the selected label for both the workflow and enrollment", async ({ page }) => {
  const fleet = firstRunFleet();
  fleet.pools.push({
    scope: "my-org",
    maxRunners: 2,
    listening: true,
    name: "build-x64",
    arch: "amd64",
  });
  await serveFleet(page, fleet);
  await signIn(page, true);
  await page.goto("/");
  await page.getByRole("combobox", { name: "Workflow label" }).selectOption("build-x64");
  await expect(page.getByRole("region", { name: "Workflow" })).toContainText("runs-on: build-x64");
  await page.getByRole("button", { name: "Add a machine" }).click();
  const sheet = page.getByRole("dialog");
  await expect(sheet.getByRole("checkbox", { name: /build-x64/ })).toBeChecked();
  await sheet.getByLabel("Jobs at once").fill("8");
  await expect(sheet).toContainText("8 slots");
});

test("find an audit event by actor, machine or IP within the selected activity", async ({
  page,
}) => {
  await serveFleet(page, busyFleet());
  await signIn(page, true);
  await serveUnary(page, "AuditService/ListAuditEvents", {
    events: [
      { id: "3", actor: "mona", action: "agent_revoked", subject: "rack-3" },
      { id: "2", actor: "octocat", action: "sign_in_refused", ip: "203.0.113.15" },
    ],
  });
  await page.goto("/access");
  const log = page.getByRole("region", { name: "Activity" });
  const search = log.getByRole("searchbox");
  await search.fill("RACK-3");
  await expect(log).toContainText("mona");
  await expect(log).not.toContainText("octocat");
  await log.getByRole("button", { name: "Refused" }).click();
  await expect(log).toContainText("No matching events");
  await search.fill("203.0");
  await expect(log).toContainText("octocat");
});

test("retrying an audit page preserves earlier events", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await signIn(page, true);
  let failed = false;
  await page.route("**/freelane.v1.AuditService/ListAuditEvents", (route) => {
    const token = route.request().postDataJSON().pageToken;
    if (!token)
      return route.fulfill({
        json: {
          events: [{ id: "2", actor: "octocat", action: "signed_in" }],
          nextPageToken: "older",
        },
      });
    if (!failed) {
      failed = true;
      return route.fulfill({ status: 503, json: { code: "unavailable", message: "Unavailable" } });
    }
    return route.fulfill({ json: { events: [{ id: "1", actor: "mona", action: "signed_out" }] } });
  });
  await page.goto("/access");
  await page.getByRole("button", { name: "Load older" }).click();
  await expect(page.getByRole("alert")).toContainText("Unavailable");
  await page.getByRole("button", { name: "Retry" }).click();
  const items = page.getByRole("listitem");
  await expect(items).toHaveCount(2);
  await expect(items.last()).toContainText("mona");
});

test("a viewer can sign out on a narrow screen", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  await serveFleet(page, busyFleet());
  await signIn(page, false);
  await page.goto("/");
  await expect(page.getByRole("button", { name: "Sign out" })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
});

test("switching from search to enrollment keeps the job open behind the dialog", async ({
  page,
}) => {
  await serveFleet(page, busyFleet());
  await signIn(page, true);
  await page.goto("/jobs/11");
  await expect(page.getByRole("link", { name: "Access" })).toBeVisible();
  await page.keyboard.press("Control+k");
  await page.getByRole("combobox").fill("add a machine");
  await page.keyboard.press("Enter");
  const sheet = page.getByRole("dialog", { name: "Add a machine" });
  await expect(sheet).toBeVisible();
  await sheet.getByRole("button", { name: "Close" }).press("Escape");
  await expect(sheet).toBeHidden();
  await expect(page).toHaveURL(/\/jobs\/11$/);
});

test("setup checks the selected label even if another machine is online", async ({ page }) => {
  const fleet = busyFleet();
  fleet.jobs = [];
  fleet.problems = [];
  await serveFleet(page, fleet);
  await signIn(page, true);
  await page.goto("/");
  const steps = page.getByRole("list", { name: "Setup" });
  await expect(steps).toContainText("homelab is connected");
  await page.getByRole("combobox", { name: "Workflow label" }).selectOption("arm");
  await steps.getByRole("button", { name: "Add a machine" }).click();
  await expect(page.getByRole("checkbox", { name: /arm/ })).toBeChecked();
});

test("a member adds their own computer with one command", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await signIn(page, false, true);
  await serveUnary(page, "AgentsService/GetAgentSetup", {
    serverUrl: "https://agents.example.com",
    downloads: true,
    workstations: true,
  });
  await page.goto("/machines");
  await page.getByRole("button", { name: "Add machine" }).click();
  const sheet = page.getByRole("dialog", { name: "Add a machine" });
  await expect(sheet.getByRole("group", { name: "Kind of machine" })).toHaveCount(0);
  await sheet.getByRole("button", { name: "macOS or Linux" }).click();
  await expect(sheet).toContainText("curl -fsSL https://agents.example.com/agent/install.sh | sh");
  await sheet.getByRole("button", { name: "Windows" }).click();
  await expect(sheet).toContainText("irm https://agents.example.com/agent/install.ps1 | iex");
  await expect(sheet.getByRole("status")).toHaveText("Waiting for your computer to connect…");
});

test("approving a computer's code makes it your workstation", async ({ page }) => {
  await serveFleet(page, busyFleet());
  await signIn(page, false, true);
  await serveUnary(page, "AgentsService/GetDeviceLogin", {
    host: "octobook",
    os: "darwin",
    arch: "arm64",
    ip: "203.0.113.7",
    expiresAt: new Date(Date.now() + 600_000).toISOString(),
  });
  let approved = "";
  await page.route("**/freelane.v1.AgentsService/ApproveDeviceLogin", (route) => {
    approved = route.request().postData() ?? "";
    return route.fulfill({ status: 200, contentType: "application/json", body: "{}" });
  });
  // A link that carries a code only opens the form: the code must be typed.
  await page.goto("/device?code=BCDF-GHJK");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    "Enter the code from your terminal",
  );
  await expect(page.getByRole("button", { name: "Approve" })).toHaveCount(0);
  await page.getByRole("textbox", { name: "Code" }).fill("bcdf-ghjk");
  await page.getByRole("button", { name: "Continue" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    "Make octobook your workstation?",
  );
  await expect(page.getByRole("main")).toContainText("macOS · arm64");
  await page.getByRole("button", { name: "Approve" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("octobook is your workstation");
  expect(JSON.parse(approved)).toEqual({ userCode: "BCDF-GHJK" });
});

test("a workstation says why it waits and its owner can pause it", async ({ page }) => {
  await serveFleet(page, workstationFleet());
  await signIn(page, false);
  let paused: { id?: string; until?: string } = {};
  await page.route("**/freelane.v1.AgentsService/PauseAgent", (route) => {
    paused = JSON.parse(route.request().postData() ?? "{}");
    return route.fulfill({ status: 200, contentType: "application/json", body: "{}" });
  });
  await page.goto("/machines");
  const laptop = page
    .getByRole("region", { name: "Workstations" })
    .getByRole("article", { name: "octobook" });
  await expect(laptop).toContainText("On battery · takes jobs once plugged in");
  await expect(page.getByRole("region", { name: "Labels" })).not.toContainText(
    "mona-macos26-arm64",
  );
  await expect(page.getByRole("button", { name: "Remove pi" })).toHaveCount(0);
  await laptop.getByRole("button", { name: "Pause 1 hour" }).click();
  await expect.poll(() => paused.id).toBe("w1");
  expect(Date.parse(paused.until ?? "")).toBeGreaterThan(Date.now() + 3_500_000);
});

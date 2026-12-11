// Clients for the control plane's dashboard API, which the web service
// proxies on the same origin, so the session cookie rides along.
import { createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { AgentsService, AuditService, SessionService } from "./gen/freelane/v1/console_pb";
import { FleetService } from "./gen/freelane/v1/fleet_pb";

const transport = createConnectTransport({ baseUrl: window.location.origin });

export const fleetClient = createClient(FleetService, transport);
export const sessionClient = createClient(SessionService, transport);
export const agentsClient = createClient(AgentsService, transport);
export const auditClient = createClient(AuditService, transport);

// signInPath starts GitHub sign-in on the control plane.
export const signInPath = "/auth/login";

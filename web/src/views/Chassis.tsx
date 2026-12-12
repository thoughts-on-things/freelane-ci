import { Link } from "@tanstack/react-router";
import { jobTitle, type Slot } from "../fleet/derive";
import "./rack.css";

// Reuse the same machined surfaces across every layer and machine on the page.
export function Hardware() {
  return (
    <svg aria-hidden="true" width="0" height="0" className="absolute">
      <defs>
        <linearGradient id="metal" x2=".9" y2=".75">
          <stop stopColor="#b7bab8" />
          <stop offset="1" stopColor="#737775" />
        </linearGradient>
        <linearGradient id="face" x2="1" y2=".2">
          <stop stopColor="#505352" />
          <stop offset=".04" stopColor="#747876" />
          <stop offset=".4" stopColor="#535654" />
          <stop offset=".95" stopColor="#454846" />
          <stop offset="1" stopColor="#626563" />
        </linearGradient>
        <linearGradient id="side">
          <stop stopColor="#363837" />
          <stop offset=".06" stopColor="#2b2d2d" />
          <stop offset=".95" stopColor="#1d1f1f" />
          <stop offset="1" stopColor="#414343" />
        </linearGradient>
        <linearGradient id="well" x2="0" y2="1">
          <stop stopColor="#090b0d" />
          <stop offset="1" stopColor="#272929" />
        </linearGradient>
        <pattern id="fins" width="4" height="16" patternUnits="userSpaceOnUse">
          <rect
            width="2.6"
            height="15"
            y=".5"
            rx="1"
            fill="#090a0e"
            stroke="#414344"
            strokeWidth=".6"
          />
        </pattern>
        <pattern id="perforations" width="4" height="4" patternUnits="userSpaceOnUse">
          <circle cx="2" cy="2" r="1.35" fill="#080b0f" stroke="#494c4b" strokeWidth=".45" />
        </pattern>
        <g id="lid">
          <rect
            width="125"
            height="79"
            rx="6"
            fill="url(#metal)"
            stroke="#bdc1bf"
            strokeWidth="1.4"
          />
          <rect
            x="5"
            y="5"
            width="115"
            height="69"
            rx="4"
            stroke="#535653"
            strokeOpacity=".55"
            fill="none"
          />
          <path
            d="M11 11h.1m102.9 0h.1M11 68h.1m102.9 0h.1"
            stroke="#373936"
            strokeWidth="3.5"
            strokeLinecap="round"
          />
          <rect x="84" y="16" width="22" height="48" fill="url(#fins)" rx="2" />
        </g>
        <g id="blade">
          <path d="M28-42 107-77 232-35 153 0Z" fill="#4c504e" stroke="#737775" />
          <g transform="matrix(1 .336 -1 .44 107 -77)">
            <rect x="6" y="5" width="113" height="69" rx="3" stroke="#20252e" fill="url(#side)" />
            <rect x="14" y="10" width="96" height="60" fill="url(#fins)" />
          </g>
          <path d="M28-42 153 0 232-35v21L153 22 28-20Z" fill="#090b0c" />
          <g transform="matrix(1 -.44 0 1 153 0)">
            <rect
              width="79"
              height="20"
              rx="2"
              fill="url(#side)"
              stroke="#3e4140"
              strokeWidth=".8"
            />
            <rect x="8" y="2" width="63" height="16" fill="url(#fins)" />
          </g>
          <g transform="matrix(1 .336 0 1 28 -42)">
            <rect
              width="125"
              height="20"
              rx="2"
              fill="url(#face)"
              stroke="#757977"
              strokeWidth=".7"
            />
            <rect
              x="4"
              y="2"
              width="117"
              height="16"
              rx="3"
              stroke="#737674"
              strokeWidth=".6"
              fill="url(#well)"
            />
            <rect x="43" y="4" width="64" height="12" fill="url(#perforations)" />
            <rect x="10" y="6" width="28" height="8" rx="2" fill="#050608" stroke="#383d44" />
            <rect x="13" y="8" width="22" height="4" rx="1" fill="currentColor" />
            <circle cx="114" cy="10" r="2" fill="#606362" />
          </g>
        </g>
      </defs>
    </svg>
  );
}

export const bladeLimit = 6;

export function Chassis({
  slots,
  online,
  expanded,
  highlight,
  name,
}: {
  slots: Slot[];
  online: boolean;
  expanded?: boolean;
  highlight?: number;
  name?: string;
}) {
  const visible = slots.slice(0, bladeLimit);
  // Leave room above the stack for the cover, even with all six blades lifted.
  const pitch = expanded ? Math.min(48, 150 / Math.max(1, visible.length)) : 22;
  const lift = (index: number) => 246 - (visible.length - index) * pitch;
  const interactive = online && expanded && name;
  return (
    <svg aria-hidden={!interactive} className="chassis" viewBox="0 0 260 270">
      <title>{name ?? "Machine"} slots</title>
      <ellipse
        cx="131"
        cy="205"
        rx="107"
        ry="38"
        fill="#000"
        opacity=".8"
        style={{ filter: "blur(12px)" }}
      />
      <path d="M12 196 103 155 248 204v9L157 255 12 206Z" fill="#090a0d" stroke="#343736" />
      <path
        className="plinth"
        d="M12 196 103 155 248 204 157 246Z"
        fill="#242625"
        stroke="#454847"
        strokeWidth="1.5"
        strokeLinejoin="round"
      />
      <g className={online ? "" : "opacity-60"}>
        {visible
          .map((slot, i) => (
            <g
              // biome-ignore lint/suspicious/noArrayIndexKey: Each layer represents a fixed position.
              key={i}
              className={`layer ${online ? slot.kind : "offline"}`}
              style={{
                transform: `translate(${i === highlight ? -12 : 0}px, ${lift(i + 1) - 27 + (i === highlight ? 5 : 0)}px)`,
              }}
            >
              <use href="#blade" />
              {interactive && slot.job && (
                <Link
                  to="/jobs/$jobId"
                  params={{ jobId: String(slot.job.id) }}
                  aria-label={`${name} slot ${i + 1}, ${jobTitle(slot.job)}`}
                >
                  <title>{jobTitle(slot.job)}</title>
                  <path fill="transparent" d="M28-42 153 0 232-35v21L153 22 28-20Z" />
                </Link>
              )}
            </g>
          ))
          .reverse()}
        <g className="layer" style={{ transform: `translateY(${lift(0) - 6}px)` }}>
          <path d="M28-49 153-7v8L28-41Z" fill="url(#face)" />
          <path d="M153-7 232-42v8L153 1Z" fill="url(#side)" />
          <use href="#lid" transform="matrix(1 .336 -1 .44 107 -83.76)" />
        </g>
      </g>
    </svg>
  );
}

const paths = {
  home: "M3 10 12 3l9 7v10H15V14H9V20H3Z",
  work: "M5 4H21V20H5Z M3 8H7 M3 12H7 M3 16H7 M11 9H17 M11 13H15",
  stats: "M4 20V11 M11 20V5 M18 20V8 M2 20H22",
  chat: "M5 4H19Q21 4 21 6V15Q21 17 19 17H10L4 21V17Q3 17 3 15V6Q3 4 5 4 M8 9H16 M8 12H12",
  bell: "M3 18H21L19 15V10A7 7 0 0 0 5 10V15Z M10 21Q12 23 14 21 M12 2V3",
  gear: "M10 2H14L15 5L17 6L20 5L22 9L20 11V13L22 15L20 19L17 18L15 19L14 22H10L9 19L7 18L4 19L2 15L4 13V11L2 9L4 5L7 6L9 5Z M15.5 12A3.5 3.5 0 1 0 8.5 12A3.5 3.5 0 1 0 15.5 12",
  plus: "M5 12H19 M12 5V19",
  close: "M5 5L19 19 M5 19L19 5",
  next: "M9 5L16 12L9 19",
  back: "M15 5L8 12L15 19",
  arrow: "M3 12H21L14 5 M21 12L14 19",
  ok: "M4 12L9 17L20 6",
  pause: "M8 5V19 M16 5V19",
  play: "M6 4L19 12L6 20Z",
  pulse: "M2 12H7L10 4L14 20L17 12H22",
  time: "M12 3A9 9 0 1 0 12 21A9 9 0 1 0 12 3 M12 7V12L16 14",
  flag: "M5 22V3Q9 1 13 4T21 4V14Q17 16 13 14T5 13",
  layers: "M12 3L22 8L12 13L2 8Z M2 12L12 17L22 12 M2 16L12 21L22 16",
  check: "M12 3A9 9 0 1 0 12 21A9 9 0 1 0 12 3 M8 12L11 15L16 9",
  issue: "M12 3A9 9 0 1 0 12 21A9 9 0 1 0 12 3 M12 7V13 M12 16V16.5",
  edit: "M4 16L17 3L21 7L8 20L3 21Z M14 6L18 10",
  eye: "M2 12Q12 -3 22 12Q12 27 2 12Z M15 12A3 3 0 1 0 9 12A3 3 0 1 0 15 12",
  send: "M3 3L22 12L3 21L5 12Z M5 12H14",
  folder: "M3 5H10L12 8H21V19H3Z",
};
export type SymbolName = keyof typeof paths;
export function Icon({ name, size = 18 }: { name: SymbolName; size?: number }) {
  return (
    <svg
      aria-hidden="true"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      stroke="currentColor"
      strokeWidth="1.8"
      fill="none"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d={paths[name]} />
    </svg>
  );
}

// The contour lines are decorative, not a simulated performance chart.
export function Ridge() {
  return (
    <svg
      className="ridge"
      aria-hidden="true"
      viewBox="0 0 510 196"
      preserveAspectRatio="xMaxYMax slice"
    >
      <defs>
        <linearGradient id="fade">
          <stop stopColor="#fdfbf4" stopOpacity="0" />
          <stop offset=".4" stopColor="#e76834" stopOpacity=".55" />
          <stop offset="1" stopColor="#e76834" stopOpacity=".9" />
        </linearGradient>
        <pattern id="grid" x="0" y="0" width="14" height="14" patternUnits="userSpaceOnUse">
          <circle cx="1.5" cy="1.5" r=".85" fill="#e2ccb0" />
        </pattern>
      </defs>
      <rect width="510" height="196" fill="url(#grid)" opacity=".75" />
      <circle cx="360" cy="84" r="46" fill="#f76b39" />
      <path d="M0 180Q60 180 127 131C230 60 218 193 330 115S474 88 520 42V202H0Z" fill="#fff7e9" />
      <g fill="none" stroke="url(#fade)" strokeWidth="1.25">
        {Array.from({ length: 32 }, (_, i) => (
          <path
            // biome-ignore lint/suspicious/noArrayIndexKey: The contours are fixed in place.
            key={i}
            d={`M0 ${180 + i} Q60 ${180 + i * 1.5} 127 ${131 + i * 3} C230 ${60 + i * 5} 218 ${193 + i} 330 ${115 + i * 4} S474 ${88 + i * 1.1} 520 ${42 + i * 4}`}
          />
        ))}
      </g>
    </svg>
  );
}

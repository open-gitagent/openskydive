// The product's mark, a parafoil, and its name beside it.

import { useId } from "react";

// Logo draws the mark and the product's name at height, the name in the
// colour of the text around it.
export function Logo({ height = 20 }: { height?: number }) {
  return (
    <span className="logo wordmark" style={{ fontSize: height }}>
      <Mark height={height} />
      OpenSkydive
    </span>
  );
}

// Mark draws the parafoil alone, for where the space is too tight for the
// name, such as the folded sections.
//
// Each drawing names its gradients apart: the page shows the mark in more
// than one place, and a gradient's name is shared by the whole page, so
// a hidden copy would otherwise leave the others unfilled.
export function Mark({ height = 18 }: { height?: number }) {
  const id = useId();
  const [top, centre, edge] = ["top", "centre", "edge"].map((part) => id + part);
  return (
    <svg viewBox="0 0 64 64" height={height} role="img" aria-label="OpenSkydive" className="logo">
      <defs>
        <linearGradient id={top} x1="0%" y1="0%" x2="82%" y2="90%">
          <stop stopColor="#FFAB8C" />
          <stop offset=".41" stopColor="#FF764B" />
          <stop offset="1" stopColor="#FE4B1E" />
        </linearGradient>
        <linearGradient id={centre} x1="0%" y1="0%" x2="92%" y2="75%">
          <stop stopColor="#FFB299" />
          <stop offset=".39" stopColor="#FF875F" />
          <stop offset="1" stopColor="#FB481B" />
        </linearGradient>
        <linearGradient id={edge} x1="0%" y1="0%" x2="89%" y2="100%">
          <stop stopColor="#FFA88B" />
          <stop offset=".5" stopColor="#FF7047" />
          <stop offset="1" stopColor="#EB4117" />
        </linearGradient>
      </defs>
      <g transform="rotate(-13 32 32)">
        <path fill="#BD3717" d="M4 38.5Q9 32 19 35.6Q25 28 37.8 32.4Q48 24.8 60 30.1L55 36.7Q47 33 40 36.1L35.8 40.2Q27.5 37 21 40.6L17.8 44.8Q9 42.6 4 45Z" />
        <path fill={`url(#${top})`} d="M3.5 40.6C4.5 25.6 12.3 15 21.6 14.8C24.3 14.7 26.9 15.4 29 16.8C22.6 20.9 18.5 28.6 17.9 35.9C13.1 34.7 8.2 36.1 3.5 40.6Z" />
        <path fill={`url(#${centre})`} d="M17.9 35.9C20.4 22.5 29 12 38.4 12.1C42.3 12.1 45.7 13.4 48 15.3C41.5 19.8 37.9 25.3 36.3 32.1C29.3 30.1 24 31.2 17.9 35.9Z" />
        <path fill={`url(#${edge})`} d="M36.3 32.1C39.4 19.4 47.3 12.2 53.9 13.5C60.6 14.9 63.5 22 61.5 31.5C53.5 25.8 45 26.8 36.3 32.1Z" />
        <path fill="#F04B22" d="M7.3 44.1C13.1 46.9 17.5 49.1 23.6 52.1C33.9 46.4 42.5 41.5 52.9 36C43.3 43.7 32.9 51.3 23.9 57C16.9 52 12.1 48.2 7.3 44.1Z" />
      </g>
    </svg>
  );
}

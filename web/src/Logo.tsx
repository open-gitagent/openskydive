// The product's mark, a canopy, and its name beside it.

// Logo draws the mark and the product's name at height, the canopy in
// violet and the name in the colour of the text around it.
export function Logo({ height = 20 }: { height?: number }) {
  return (
    <span className="logo wordmark" style={{ fontSize: height }}>
      <Mark height={height} />
      OpenSkydive
    </span>
  );
}

// Mark draws the canopy alone, for where the space is too tight for the
// name, such as the folded sections.
export function Mark({ height = 18 }: { height?: number }) {
  return (
    <svg viewBox="0 0 24 24" height={height} role="img" aria-label="OpenSkydive" className="logo">
      <path fill="var(--violet)" d="M2 11a10 10 0 0 1 20 0Z" />
      <path fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" d="M2.5 11L12 22l9.5-11M12 11v11" />
    </svg>
  );
}

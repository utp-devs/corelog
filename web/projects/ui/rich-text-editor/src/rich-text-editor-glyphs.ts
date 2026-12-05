/**
 * Stroke paths on a 24 px grid for the toolbar tools that the icon font does not cover. They are
 * drawn in the current text color, like the font icons next to them.
 */
export const EDITOR_GLYPHS = {
  heading: ['M6 4v16', 'M18 4v16', 'M6 12h12'],
  bold: ['M7 4h6a4 4 0 0 1 0 8H7z', 'M7 12h7a4 4 0 0 1 0 8H7z'],
  italic: ['M10 4h8', 'M6 20h8', 'M14 4l-4 16'],
  strikethrough: [
    'M4 12h16',
    'M16.5 6.5C15.6 5 14 4 12 4 9.2 4 7.5 5.5 7.5 7.5c0 1.6 1 2.8 3 3.5',
    'M7.5 17.5C8.4 19 10 20 12 20c2.8 0 4.5-1.5 4.5-3.5 0-.9-.3-1.7-1-2.3',
  ],
  numberedList: [
    'M11 6h9',
    'M11 12h9',
    'M11 18h9',
    'M4 5l1.5-1v5',
    'M4 15.5a1.5 1.5 0 0 1 3 0c0 1-3 2-3 3.5h3',
  ],
  quote: ['M5 5v14', 'M10 7h9', 'M10 12h9', 'M10 17h6'],
} as const satisfies Record<string, readonly string[]>;

export type EditorGlyph = keyof typeof EDITOR_GLYPHS;

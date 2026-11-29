// Copy and data taken from the V0 spec. Nothing here comes from the code.

export const PITCH =
  'Some things are good for us but hard to start. Momentum keeps us moving in the right direction. Build your first rhythm and start taking steps today.';

export const BOTH_LINE = 'New here or coming back, this one button does both.';

export interface SuggestedTempo {
  /** Option name on Pick your first rhythm. */
  name: string;
  /** Build button text, exactly as the spec writes it (case-insensitive match). */
  buildButton: string;
  smallStep: string | null;
  unit: string | null;
  /** Numeric amounts for Light, Steady, Strong. null where the spec gives words. */
  amounts: [number | null, number | null, number | null];
  picks: string[];
}

// Workflow 2, "Suggested tempos".
export const RHYTHMS: SuggestedTempo[] = [
  {
    name: 'Prayer',
    buildButton: 'Build my Prayer rhythm',
    smallStep: '2 minutes of quiet',
    unit: 'minutes',
    amounts: [1, 2, 5],
    picks: ['Gratitude', 'Scripture', 'For others', 'Listening', 'With family'],
  },
  {
    name: 'Running',
    buildButton: 'Build my Running rhythm',
    smallStep: 'One mile',
    unit: 'miles',
    amounts: [0.5, 1, 3],
    picks: ['Hills', 'Track', 'Treadmill', 'Trail', 'With friends'],
  },
  {
    name: 'Chores',
    buildButton: 'Build my Chores rhythm',
    smallStep: 'Clear one surface',
    unit: 'surfaces',
    amounts: [null, 1, 3], // Light is "part of one"
    picks: ['Kitchen', 'Laundry', 'Living room', 'Bedroom', 'Paperwork'],
  },
  {
    name: 'Reading',
    buildButton: 'Build my Reading rhythm',
    smallStep: 'One page',
    unit: 'pages',
    amounts: [null, 1, 5], // Light is "a paragraph"
    picks: ['Bible', 'Fiction', 'Non-fiction', 'Audiobook', 'Before bed'],
  },
  {
    name: 'Journal',
    buildButton: 'Build my Journal rhythm',
    smallStep: 'One sentence',
    unit: 'sentences',
    amounts: [null, 1, 3], // Light is "one word"
    picks: ['Gratitude', 'Worries', 'Plans', 'Prayer', 'Highlights'],
  },
];

export const SOMETHING_ELSE = {
  name: 'Something else',
  buildButton: 'Name your rhythm',
};

export const OPTION_NAMES = [...RHYTHMS.map((r) => r.name), SOMETHING_ELSE.name];

export const WEEKDAYS = [
  'Monday',
  'Tuesday',
  'Wednesday',
  'Thursday',
  'Friday',
  'Saturday',
  'Sunday',
] as const;

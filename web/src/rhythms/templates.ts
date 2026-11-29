// The six choices on Pick your first rhythm and their suggested tempos, from
// the V0 spec's "Suggested tempos" table. These are web app data: the server
// stores whatever tempo the person accepts.

export type TemplateId = "prayer" | "running" | "chores" | "reading" | "journal" | "custom";

export interface Template {
  id: TemplateId;
  /** Label on Pick your first rhythm, and the suggested name. */
  label: string;
  /** Icon key stored on the rhythm. */
  icon: string;
  smallStep: string;
  /** Plural unit, or "" for word-only sizes. */
  unit: string;
  /** Light, Steady and Strong amounts in the unit (Steady is the small step). */
  sizes: [number, number, number];
  /** How far one tap of − or + moves an amount of 1 or more. */
  increment: number;
  picks: string[];
}

export const templates: Template[] = [
  {
    id: "prayer",
    label: "Prayer",
    icon: "prayer",
    smallStep: "2 minutes of quiet",
    unit: "minutes",
    sizes: [1, 2, 5],
    increment: 1,
    picks: ["Gratitude", "Scripture", "For others", "Listening", "With family"],
  },
  {
    id: "running",
    label: "Running",
    icon: "running",
    smallStep: "One mile",
    unit: "miles",
    sizes: [0.5, 1, 3],
    increment: 0.25,
    picks: ["Hills", "Track", "Treadmill", "Trail", "With friends"],
  },
  {
    id: "chores",
    label: "Chores",
    icon: "chores",
    smallStep: "Clear one surface",
    unit: "surfaces",
    // "part of one" in the spec.
    sizes: [0.5, 1, 3],
    increment: 1,
    picks: ["Kitchen", "Laundry", "Living room", "Bedroom", "Paperwork"],
  },
  {
    id: "reading",
    label: "Reading",
    icon: "reading",
    smallStep: "One page",
    unit: "pages",
    // "a paragraph" in the spec.
    sizes: [0.25, 1, 5],
    increment: 1,
    picks: ["Bible", "Fiction", "Non-fiction", "Audiobook", "Before bed"],
  },
  {
    id: "journal",
    label: "Journal",
    icon: "journal",
    smallStep: "One sentence",
    unit: "sentences",
    // "one word" in the spec.
    sizes: [0.25, 1, 3],
    increment: 1,
    picks: ["Gratitude", "Worries", "Plans", "Prayer", "Highlights"],
  },
  {
    id: "custom",
    label: "Something else",
    icon: "custom",
    smallStep: "",
    unit: "",
    // Used only if the person adds a unit.
    sizes: [0.5, 1, 3],
    increment: 1,
    picks: [],
  },
];

export const templateHints: Record<TemplateId, string> = {
  prayer: "2 minutes of quiet",
  running: "One mile",
  chores: "Clear one surface",
  reading: "One page",
  journal: "One sentence",
  custom: "Pick a name and a small step",
};

export function findTemplate(id: string | null | undefined): Template | undefined {
  return templates.find((t) => t.id === id);
}

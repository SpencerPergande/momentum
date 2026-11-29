/** Message is a line in the map's status region. */
export interface Message {
  text: string;
  /** Undo, where the spec gives it. */
  undo?: () => Promise<void>;
}

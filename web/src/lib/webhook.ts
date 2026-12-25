// eventTypes are the types of mast's events that a webhook may take, as
// event/event.go has them.
export const eventTypes = ["flag.release.published", "flag.killed", "experiment.concluded", "event.ingested"];

const matches = (pattern: string, type: string) => pattern === "*" || pattern === type || (pattern.endsWith(".*") && type.startsWith(pattern.slice(0, -1)));

// picked are the types that patterns take. None is every type.
export const picked = (patterns?: string[]) => (patterns?.length ? eventTypes.filter((type) => patterns.some((p) => matches(p, type))) : eventTypes);

// chosen is what is saved of picked types: nothing for all of them, so that
// the webhook takes those of a later mast too.
export const chosen = (types: string[]) => (eventTypes.every((x) => types.includes(x)) ? [] : types);

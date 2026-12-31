type Person = { id: string; display: string };

/*
askerName is how the console names somebody on a conversation's list.

The directory allows two people the same display name, and a picker offering
two identical choices, or two remove buttons with one accessible name, makes the
person choose blind. Where a name is shared the id is said beside it; where the
picker cannot name somebody at all, the id stands alone.
*/
export function askerName(offered: readonly Person[], id: string) {
  const display = offered.find((one) => one.id === id)?.display;
  if (!display) return id;
  const shared = offered.filter((one) => one.display === display).length > 1;
  return shared ? `${display} (${id})` : display;
}

export interface Named {
  id: string;
  display: string;
}

/**
 * What a picker shows for each person. A link lends the person's authority,
 * so two people of one name are told apart by the id, which nobody shares.
 */
export function personLabels(people: readonly Named[]): Map<string, string> {
  const seen = new Map<string, number>();
  for (const person of people) {
    seen.set(person.display, (seen.get(person.display) ?? 0) + 1);
  }
  return new Map(
    people.map((person) => [
      person.id,
      (seen.get(person.display) ?? 0) > 1 || !person.display
        ? `${person.display || person.id} (${person.id})`
        : person.display,
    ]),
  );
}

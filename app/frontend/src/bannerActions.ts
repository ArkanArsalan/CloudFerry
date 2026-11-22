// Pure, no runtime imports. While the delete-guard card is on screen it is the single place to act.
export function bannerHasActions(kind: string, guardCardShowing: boolean): boolean {
  return !(kind === "needs-you" && guardCardShowing);
}

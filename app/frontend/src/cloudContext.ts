// The cloud of the main pair, for the wording of components that do not receive a pair.
import { createContext, useContext } from "react";
import { ICLOUD, shortCloud } from "./cloud";

export const CloudContext = createContext(ICLOUD);

/** `label` is the full name ("iCloud Drive"), `name` the one used in sentences ("iCloud"). */
export function useCloud() {
  const label = useContext(CloudContext);
  return { label, name: shortCloud(label) };
}

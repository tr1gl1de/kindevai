/**
 * KIN-598: a lazy page or dialog keeps its name (easier to find in the browser and in a test); a shared chunk gets its
 * hash only, as its name is repeated in every list of chunks to preload, which are part of the first load.
 */
export const chunkFileNames = ({ isDynamicEntry }: { isDynamicEntry: boolean }) => (isDynamicEntry ? "assets/[name]-[hash].js" : "assets/[hash].js");

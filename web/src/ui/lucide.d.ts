// The package describes only its index, which would bring every icon; each is imported from its own file (ui/icons.ts).
declare module "lucide/dist/esm/icons/*.mjs" {
  const icon: import("./Icon").IconNode;
  export default icon;
}

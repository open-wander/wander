package components

// SidebarSectionFor returns the label and path of the sidebar item that owns
// currentPath, so error pages can name the section without a second mapping
// of paths to sections.
func SidebarSectionFor(currentPath string) (label, path string, ok bool) {
	for _, section := range sidebarSections(true) {
		for _, item := range section.Items {
			if isPathActive(currentPath, item.Path) {
				return item.Label, item.Path, true
			}
		}
	}
	return "", "", false
}

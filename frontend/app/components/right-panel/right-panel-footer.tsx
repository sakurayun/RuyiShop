import * as React from "react"
import { createPortal } from "react-dom"

import { useRightPanel } from "~/components/right-panel/right-panel-provider"

export function RightPanelFooter({ children }: { children: React.ReactNode }) {
  const { footerNode } = useRightPanel()
  if (!footerNode) return null
  return createPortal(children, footerNode)
}

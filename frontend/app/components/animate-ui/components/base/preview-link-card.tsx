import * as React from 'react';

import {
  PreviewCard as PreviewLinkCardPrimitive,
  PreviewCardTrigger as PreviewLinkCardTriggerPrimitive,
  PreviewCardPortal as PreviewLinkCardPortalPrimitive,
  PreviewCardPositioner as PreviewLinkCardPositionerPrimitive,
  PreviewCardPopup as PreviewLinkCardPopupPrimitive,
  PreviewCardBackdrop as PreviewLinkCardBackdropPrimitive,
  type PreviewCardProps as PreviewLinkCardPrimitiveProps,
  type PreviewCardTriggerProps as PreviewLinkCardTriggerPrimitiveProps,
  type PreviewCardPositionerProps as PreviewLinkCardPositionerPrimitiveProps,
  type PreviewCardPopupProps as PreviewLinkCardPopupPrimitiveProps,
  type PreviewCardBackdropProps as PreviewLinkCardBackdropPrimitiveProps,
} from '~/components/animate-ui/primitives/base/preview-card';
import { cn } from '~/lib/utils';

type PreviewLinkCardProps = PreviewLinkCardPrimitiveProps & {
  href: string;
  src?: string;
  width?: number;
  height?: number;
};

const PreviewLinkCardContext = React.createContext<{
  href: string;
  src?: string;
  width: number;
  height: number;
} | null>(null);

function usePreviewLinkCardCtx() {
  const ctx = React.useContext(PreviewLinkCardContext);
  if (!ctx) {
    throw new Error('PreviewLinkCard parts must be used within PreviewLinkCard');
  }
  return ctx;
}

function PreviewLinkCard({
  href,
  src,
  width = 240,
  height = 135,
  children,
  ...props
}: PreviewLinkCardProps) {
  const imageSrc =
    src ??
    `https://api.microlink.io/?url=${encodeURIComponent(href)}&screenshot=true&meta=false&embed=screenshot.url&viewport.isMobile=true&viewport.deviceScaleFactor=1&viewport.width=${width * 3}&viewport.height=${height * 3}`;

  return (
    <PreviewLinkCardContext.Provider
      value={{ href, src: imageSrc, width, height }}
    >
      <PreviewLinkCardPrimitive {...props}>{children}</PreviewLinkCardPrimitive>
    </PreviewLinkCardContext.Provider>
  );
}

type PreviewLinkCardTriggerProps = PreviewLinkCardTriggerPrimitiveProps;

function PreviewLinkCardTrigger(props: PreviewLinkCardTriggerProps) {
  return <PreviewLinkCardTriggerPrimitive {...props} />;
}

type PreviewLinkCardPanelProps = PreviewLinkCardPositionerPrimitiveProps &
  PreviewLinkCardPopupPrimitiveProps;

function PreviewLinkCardPanel({
  className,
  align = 'center',
  sideOffset = 4,
  style,
  children,
  ...props
}: PreviewLinkCardPanelProps) {
  return (
    <PreviewLinkCardPortalPrimitive>
      <PreviewLinkCardPositionerPrimitive
        align={align}
        sideOffset={sideOffset}
        className="z-50"
        {...props}
      >
        <PreviewLinkCardPopupPrimitive
          className={cn(
            'border origin-(--transform-origin) rounded-md shadow-md outline-hidden overflow-hidden',
            className,
          )}
          style={style}
        >
          {children}
        </PreviewLinkCardPopupPrimitive>
      </PreviewLinkCardPositionerPrimitive>
    </PreviewLinkCardPortalPrimitive>
  );
}

type PreviewLinkCardBackdropProps = PreviewLinkCardBackdropPrimitiveProps;

function PreviewLinkCardBackdrop(props: PreviewLinkCardBackdropProps) {
  return <PreviewLinkCardBackdropPrimitive {...props} />;
}

type PreviewLinkCardImageProps = Omit<
  React.ComponentProps<'img'>,
  'src' | 'width' | 'height'
>;

function PreviewLinkCardImage({
  alt = 'preview image',
  ...props
}: PreviewLinkCardImageProps) {
  const { src, width, height } = usePreviewLinkCardCtx();
  return <img src={src} width={width} height={height} alt={alt} {...props} />;
}

export {
  PreviewLinkCard,
  PreviewLinkCardTrigger,
  PreviewLinkCardPanel,
  PreviewLinkCardBackdrop,
  PreviewLinkCardImage,
  type PreviewLinkCardProps,
  type PreviewLinkCardTriggerProps,
  type PreviewLinkCardPanelProps,
  type PreviewLinkCardBackdropProps,
  type PreviewLinkCardImageProps,
};

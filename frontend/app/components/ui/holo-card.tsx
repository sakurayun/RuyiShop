"use client";

import type React from "react";
import { useRef, useState, useCallback } from "react";
import Tilt from "react-parallax-tilt";
import { cn } from "~/lib/utils";
import "./holo-card.css";

// ============================================================================
// Types
// ============================================================================

export interface HoloCardDisplayData {
	/** Primary name displayed on the card */
	name: string;
	/** Secondary text (e.g., personality phrase, tagline) */
	subtitle?: string;
	/** Extended description shown on the back of the card */
	description?: string;
	/** Primary identifier (e.g., user number, ID) */
	primaryId?: string | number;
	/** Secondary info (e.g., member since date) */
	secondaryInfo?: string;
	/** Background image URL */
	backgroundImage?: string;
	/** Badge/tag text (e.g., house name, role) */
	badge?: string;
	/** Overlay color for the card */
	overlayColor?: string;
	/** Overlay opacity (0-100) */
	overlayOpacity?: number;
}

export interface HoloCardBranding {
	/** Primary logo image URL（或直接给一个 ReactNode 替换图片） */
	logo?: string;
	/** Logo alt text */
	logoAlt?: string;
	/** Icon shown in various places */
	icon?: string;
	/** Icon alt text */
	iconAlt?: string;
	/** 自定义渲染的 logo（优先于 logo URL） */
	logoNode?: React.ReactNode;
	/** 自定义渲染的 icon（优先于 icon URL） */
	iconNode?: React.ReactNode;
}

export interface HoloCardProps {
	/** Card display data */
	data: HoloCardDisplayData;
	/** Card dimensions */
	height?: number;
	width?: number;
	/** Show sparkle animation effect */
	showSparkles?: boolean;
	/** Force card to show front or back (disables flip) */
	forceSide?: "front" | "back";
	/** Custom branding (logos, icons) */
	branding?: HoloCardBranding;
	/** Additional CSS classes */
	className?: string;
	/** Children rendered inside the card */
	children?: React.ReactNode;
	/** Callback when card is flipped */
	onFlip?: (isFlipped: boolean) => void;
	/** 让背面渲染与正面相同的内容（用于"前后一致"的展示场景） */
	mirrorBack?: boolean;
	/** 紧凑模式：缩小内部文字 / 间距，适配较小的卡片尺寸 */
	compact?: boolean;
	/** 受控翻面：传入则忽略内部状态，由父组件决定正面 / 背面 */
	flipped?: boolean;
}

// ============================================================================
// Default Values
// ============================================================================

const DEFAULT_BACKGROUND =
	"https://i.pinimg.com/1200x/27/0a/74/270a74bdc412f9eeae4d2403ebc9bd63.jpg";

const DEFAULT_BRANDING: HoloCardBranding = {
	logo: "/logo-rounded.png",
	logoAlt: "Logo",
	icon: "/logo-rounded.png",
	iconAlt: "Icon",
};

// ============================================================================
// Component
// ============================================================================

export const HoloCard = ({
	data,
	height = 446,
	width = 320,
	showSparkles = true,
	forceSide,
	branding = DEFAULT_BRANDING,
	className,
	children,
	onFlip,
	mirrorBack = false,
	compact = false,
	flipped,
}: HoloCardProps) => {
	const [hover, setHover] = useState(false);
	const [animated, setAnimated] = useState(true);
	const [internalFlipped, setInternalFlipped] = useState(false);
	const isControlled = flipped !== undefined;
	const isFlipped = isControlled ? flipped : internalFlipped;
	const [activeBackgroundPosition, setActiveBackgroundPosition] = useState({
		tp: 0,
		lp: 0,
	});
	const ref = useRef<HTMLDivElement>(null);

	const {
		name,
		subtitle,
		description,
		primaryId,
		secondaryInfo,
		backgroundImage = DEFAULT_BACKGROUND,
		badge,
		overlayColor,
		overlayOpacity = 40,
	} = data;

	const handleCardClick = useCallback(() => {
		if (!forceSide) {
			const newFlippedState = !isFlipped;
			if (!isControlled) setInternalFlipped(newFlippedState);
			onFlip?.(newFlippedState);
		}
	}, [forceSide, isFlipped, isControlled, onFlip]);

	const handleOnMouseMove = useCallback(
		(event: React.MouseEvent<HTMLDivElement>) => {
			setAnimated(false);
			setHover(true);

			const card = ref.current;
			const l = event.nativeEvent.offsetX;
			const t = event.nativeEvent.offsetY;

			const h = card ? card.clientHeight : 0;
			const w = card ? card.clientWidth : 0;

			const px = Math.abs(Math.floor((100 / w) * l) - 100);
			const py = Math.abs(Math.floor((100 / h) * t) - 100);

			const lp = 50 + (px - 50) / 1.5;
			const tp = 50 + (py - 50) / 1.5;

			setActiveBackgroundPosition({ lp, tp });
		},
		[],
	);

	const handleOnTouchMove = useCallback(
		(event: React.TouchEvent<HTMLDivElement>) => {
			setAnimated(false);
			setHover(true);

			const card = ref.current;
			if (!card) return;

			const touch = event.touches[0];
			const rect = card.getBoundingClientRect();
			const l = touch.clientX - rect.left;
			const t = touch.clientY - rect.top;

			const h = card.clientHeight;
			const w = card.clientWidth;

			const px = Math.abs(Math.floor((100 / w) * l) - 100);
			const py = Math.abs(Math.floor((100 / h) * t) - 100);

			const lp = 50 + (px - 50) / 1.5;
			const tp = 50 + (py - 50) / 1.5;

			setActiveBackgroundPosition({ lp, tp });
		},
		[],
	);

	const handleOnMouseOut = useCallback(() => {
		setHover(false);
		setAnimated(true);
	}, []);

	const effectiveFlipped = forceSide ? forceSide === "back" : isFlipped;

	// Static mode styles for download/static rendering
	const containerStyle = forceSide
		? {
				perspective: "none",
				transform: "none",
			}
		: {
				perspective: "1000px",
				cursor: "pointer",
			};

	const innerStyle = forceSide
		? {
				transform: "none",
				position: "relative" as const,
				height: `${height}px`,
				width: `${width}px`,
			}
		: {
				transformStyle: "preserve-3d" as const,
				transform: effectiveFlipped ? "rotateY(180deg)" : "rotateY(0deg)",
				height: `${height}px`,
				width: `${width}px`,
			};

	const frontStyle = forceSide
		? {
				display: forceSide === "front" ? "block" : "none",
				position: "absolute" as const,
				inset: 0,
			}
		: {
				position: "absolute" as const,
				inset: 0,
				backfaceVisibility: "hidden" as const,
				WebkitBackfaceVisibility: "hidden" as const,
			};

	const backStyle = forceSide
		? {
				display: forceSide === "back" ? "block" : "none",
				position: "absolute" as const,
				inset: 0,
				transform: "none",
			}
		: {
				position: "absolute" as const,
				inset: 0,
				backfaceVisibility: "hidden" as const,
				WebkitBackfaceVisibility: "hidden" as const,
				transform: "rotateY(180deg)",
			};

	const holoCardClasses = cn(
		"holo-card",
		hover && "holo-card--active",
		animated && "holo-card--animated",
		showSparkles && "holo-card--sparkles",
	);

	const holoCardStyle = {
		"--holo-width": `${width}px`,
		"--holo-height": `${height}px`,
		backgroundImage: `url(${backgroundImage})`,
		backgroundPosition: hover
			? `${activeBackgroundPosition.lp}% ${activeBackgroundPosition.tp}%`
			: "center",
	} as React.CSSProperties;

	// Overlay component
	const OverlayLayer = overlayColor ? (
		<div
			className="pointer-events-none absolute inset-0 z-[3]"
			style={{
				background: overlayColor,
				mixBlendMode: "overlay",
				opacity: overlayOpacity / 100,
			}}
		/>
	) : null;

	// Front card content
	const FrontContent = (
		<div
			className={cn(
				"pointer-events-none absolute z-[2] flex h-full w-full flex-col items-start justify-end text-white transition",
				compact ? "p-2" : "p-3",
			)}
		>
			{/* Top bar with logo and badge */}
			<div
				className={cn(
					"absolute left-0 flex w-full justify-between",
					compact ? "top-2 px-2" : "top-4 px-3",
				)}
			>
				{(branding.logoNode || branding.logo) && (
					<div
						className={cn(
							"rounded-full bg-white/30 font-serif font-light text-white/70 backdrop-blur-md",
							compact ? "p-0.5 px-2 text-[11px]" : "p-1 px-2 text-xl",
						)}
					>
						{branding.logoNode ?? (
							<img
								src={branding.logo}
								alt={branding.logoAlt || "Logo"}
								width={100}
								height={30}
								className={cn(
									"w-auto object-contain",
									compact ? "h-[16px]" : "h-[30px]",
								)}
								draggable={false}
							/>
						)}
					</div>
				)}
				{badge && (
					<div
						className={cn(
							"rounded-full bg-white/20 font-serif font-light text-white/70 backdrop-blur-md",
							compact
								? "p-0.5 px-2 text-[11px] tabular-nums"
								: "p-1 px-4 text-xl",
						)}
					>
						{badge}
					</div>
				)}
			</div>

			{/* Background icon */}
			{branding.iconNode
				? (
					<div className="pointer-events-none absolute inset-0 flex items-center justify-center scale-125 opacity-10">
						{branding.iconNode}
					</div>
				)
				: branding.icon && (
					<img
						src={branding.icon}
						alt={branding.iconAlt || "Icon"}
						className="absolute inset-0 size-full scale-125 object-contain opacity-10"
						draggable={false}
					/>
				)}

			{/* Bottom info card */}
			<div
				className={cn(
					"relative flex w-full flex-col overflow-hidden rounded-2xl bg-black/20 backdrop-blur-md",
					compact ? "gap-0.5 p-2" : "gap-1 p-3",
				)}
			>
				<div
					className={cn(
						"font-serif font-bold text-white",
						compact ? "text-base leading-tight" : "text-4xl",
					)}
				>
					{name}
				</div>
				{subtitle && (
					<div
						className={cn(
							"font-light text-white italic",
							compact
								? "line-clamp-2 text-[11px] leading-snug"
								: "mb-10 text-base",
						)}
					>
						{subtitle}
					</div>
				)}

				<div className="flex w-full items-center justify-between">
					<div className="flex flex-col items-start gap-1">
						{primaryId && (
							<span
								className={cn(
									"text-white/80",
									compact ? "text-[11px]" : "text-sm",
								)}
							>
								User {primaryId}
							</span>
						)}
						{secondaryInfo && (
							<span
								className={cn(
									"text-white/50",
									compact ? "text-[10px]" : "text-xs",
								)}
							>
								{secondaryInfo}
							</span>
						)}
					</div>

					{(branding.iconNode || branding.icon) && (
						<div className="flex gap-2">
							{branding.iconNode ?? (
								<img
									src={branding.icon}
									alt={branding.iconAlt || "Icon"}
									width={30}
									height={30}
									className={cn(
										"object-contain",
										compact ? "size-[18px]" : "size-[30px]",
									)}
									draggable={false}
								/>
							)}
						</div>
					)}
				</div>
			</div>
		</div>
	);

	// Back card content
	const BackContent = (
		<div className="pointer-events-none absolute z-[2] flex h-full w-full flex-col items-start justify-between p-3 text-white">
			<div className="flex w-full flex-col gap-4">
				{/* Top bar */}
				<div className="flex items-center justify-between">
					{(branding.logoNode || branding.logo) && (
						<div className="rounded-full bg-white/30 p-1 px-2 backdrop-blur-md">
							{branding.logoNode ?? (
								<img
									src={branding.logo}
									alt={branding.logoAlt || "Logo"}
									width={80}
									height={24}
									className="h-[24px] w-auto object-contain"
									draggable={false}
								/>
							)}
						</div>
					)}
					{badge && (
						<div className="rounded-full bg-white/20 p-1 px-3 font-serif text-xl font-light text-white/70 backdrop-blur-md">
							{badge}
						</div>
					)}
				</div>

				{/* Bio section */}
				<div className="relative overflow-hidden rounded-2xl bg-black/20 p-4 backdrop-blur-md">
					<div className="mb-2 font-serif text-2xl font-bold text-white">
						{name}
					</div>
					{subtitle && (
						<div className="mb-4 text-sm font-light text-white/80 italic">
							{subtitle}
						</div>
					)}
					{description && (
						<p className="text-sm text-white/80">{description}</p>
					)}
				</div>
			</div>

			{/* Bottom info */}
			<div className="flex w-full items-center justify-between rounded-xl bg-black/20 p-3 backdrop-blur-md">
				<div className="flex flex-col gap-1">
					<span className="text-xs text-white/50">Member Since</span>
					<span className="text-sm font-medium text-white/80">
						{secondaryInfo || "—"}
					</span>
				</div>
				<div className="flex flex-col items-end gap-1">
					<span className="text-xs text-white/50">User ID</span>
					<span className="text-sm font-medium text-white/80">
						{primaryId || "—"}
					</span>
				</div>
			</div>
		</div>
	);

	// Render card face (either static or with tilt)
	const renderCardFace = (
		content: React.ReactNode,
		isStatic: boolean = false,
	) => {
		if (isStatic || forceSide) {
			return (
				<div className="relative h-full w-full overflow-hidden rounded-2xl shadow-xl">
					{OverlayLayer}
					{content}
					<div ref={ref} className={holoCardClasses} style={holoCardStyle}>
						{children}
					</div>
				</div>
			);
		}

		return (
			<Tilt className="relative h-full w-full overflow-hidden rounded-2xl p-0! shadow-xl">
				{OverlayLayer}
				{content}
				<div
					ref={ref}
					className={holoCardClasses}
					style={holoCardStyle}
					onMouseMove={handleOnMouseMove}
					onTouchMove={handleOnTouchMove}
					onMouseOut={handleOnMouseOut}
					onBlur={handleOnMouseOut}
				>
					{children}
				</div>
			</Tilt>
		);
	};

	const handleKeyDown = useCallback(
		(event: React.KeyboardEvent) => {
			if (event.key === "Enter" || event.key === " ") {
				event.preventDefault();
				handleCardClick();
			}
		},
		[handleCardClick],
	);

	return (
		<div
			className={cn(forceSide ? "" : "perspective-1000", className)}
			onClick={handleCardClick}
			onKeyDown={!forceSide ? handleKeyDown : undefined}
			role={!forceSide ? "button" : undefined}
			tabIndex={!forceSide ? 0 : undefined}
			title={
				!forceSide ? `Profile card for ${name}. Click to flip.` : undefined
			}
			style={containerStyle}
		>
			<div
				className={
					forceSide ? "relative" : "relative transition-transform duration-700"
				}
				style={innerStyle}
			>
				{/* Front Side */}
				<div style={frontStyle}>
					{renderCardFace(FrontContent, !!forceSide)}
				</div>

				{/* Back Side */}
				<div style={backStyle}>
					{renderCardFace(mirrorBack ? FrontContent : BackContent, !!forceSide)}
				</div>
			</div>
		</div>
	);
};

export default HoloCard;

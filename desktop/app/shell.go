package app

import (
	"fmt"
	"strings"
	"time"

	"jinx-desktop/client"
	"jinx-desktop/components"
	"jinx-desktop/theme"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

// View renders the executive JINX 运营监看台 shell: calm 4-item collapsible
// vibrancy sidebar, Liquid Glass floating top bar with time range & live status,
// active view, drawers, and modals.
func (s *Store) View(c *ui.Context) {
	sysDark := c.Theme().Dark
	if !s.themeInit {
		s.themeInit = true
		s.lastSystemDark = sysDark
		if !s.themeExplicit {
			s.DarkMode = sysDark
		}
	} else if sysDark != s.lastSystemDark {
		s.lastSystemDark = sysDark
		if !s.themeExplicit {
			s.DarkMode = sysDark
		}
	}
	p := theme.Brand(c, s.DarkMode)

	c.OnShortcut(ui.Super|ui.Ctrl, ui.KeyS, s.ToggleSidebar)
	c.OnShortcut(ui.Cmd, ui.KeyR, func() {
		if !s.Busy {
			s.TriggerRefresh(c)
		}
	})

	if s.pendingToast != "" {
		c.Toast(s.pendingToast)
		s.pendingToast = ""
	}

	vibrant := c.Vibrancy() && !c.Preferences().ReduceTransparency
	if vibrant {
		c.Root().Background(ui.Transparent)
	}

	row := ui.Row(c).Fill().AlignItems(ui.Stretch)
	if !vibrant {
		row.Background(p.WindowBg)
	}

	targetW := float32(236)
	if s.SidebarCollapsed {
		targetW = 80
	}
	animDur := 250 * time.Millisecond
	if c.Preferences().ReduceMotion {
		animDur = 0
	}
	sidebarW := row.Animate("sidebarW", targetW, animDur)

	row.Children(func() {
		s.renderSidebarPane(c, p, sidebarW, vibrant)
		ui.Box(c).Width(1).Shrink(0).Background(p.Line)

		ui.Column(c).Grow(1).FillHeight().MinHeight(0).Background(p.WindowBg).Children(func() {
			s.renderMainContentPane(c, p)
		})
	})

	s.renderDrawers(c, p)
	s.renderModals(c, p)
}

func (s *Store) renderMainContentPane(c *ui.Context, p theme.Palette) {
	const barH float32 = 56
	const edgeH float32 = 68

	ui.Box(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Scroll(c).Fill().ScrollbarInsets(edgeH, 0, 0).Children(func() {
			ui.Column(c).FillWidth().Padding(edgeH+12, 24, 28, 24).Gap(16).Children(func() {
				if s.LastError != "" {
					s.renderErrorBanner(c, p)
				}
				switch s.ActiveView {
				case ViewFeed:
					s.renderFeedView(c, p)
				case ViewTargets:
					s.renderTargetsView(c, p)
				case ViewSettings:
					s.renderSettingsView(c, p)
				default:
					s.renderOverviewView(c, p)
				}
			})
		})

		if !c.Preferences().ReduceTransparency {
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(edgeH).
				PassThrough().
				Material(glass.ScrollEdge{Background: p.WindowBg})
		} else {
			ui.Column(c).Absolute().Top(0).Left(0).Right(0).Height(barH).Background(p.WindowBg).Children(func() {
				ui.Box(c).Grow(1)
				components.InsetRule(c, p)
			})
		}

		s.renderTopBar(c, p, barH)
	})
}

func (s *Store) renderErrorBanner(c *ui.Context, p theme.Palette) {
	icons := components.Icons()
	ui.Row(c).FillWidth().Padding(12, 16).Radius(12).
		Background(p.DangerSoft).Border(1, p.Danger.Alpha(0.30)).
		Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Row(c).Grow(1).Gap(10).AlignItems(ui.Center).Children(func() {
			components.SFIcon(c, "exclamationmark.triangle.fill", icons.Alert, 15, p.Danger)
			ui.Text(c, "服务连接异常，请检查本地服务是否已启动").
				FontSize(12.5).FontWeight(500).TextColor(p.Danger)
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			if components.SecondaryButton(c, "err_retry", "重试").Disabled(s.Busy).Clicked() {
				s.TriggerRefresh(c)
			}
			if components.GhostButton(c, p, "err_open_conn", "切换数据源").Clicked() {
				s.OpenConnectionModal()
			}
		})
	})
}

func (s *Store) renderDrawers(c *ui.Context, p theme.Palette) {
	if s.FeedDrawerOpen {
		s.renderConversationDrawer(c, p)
	}
	if s.TargetDrawerOpen {
		s.renderTargetSettingsDrawer(c, p)
	}
}

func (s *Store) activeViewTitle() string {
	switch s.ActiveView {
	case ViewFeed:
		return "互动明细"
	case ViewTargets:
		return "监控管理"
	case ViewSettings:
		return "系统与设置"
	default:
		return "运营总览"
	}
}

func (s *Store) renderSidebarPane(c *ui.Context, p theme.Palette, width float32, vibrant bool) {
	alertCount := 0
	if s.MonitorOverview != nil {
		alertCount = s.MonitorOverview.KPI.AlertCount
	}

	bar := c.TitleBar()
	topInset := bar.Bottom + 10
	if bar.Height > topInset {
		topInset = bar.Height
	}
	if topInset < 46 {
		topInset = 46
	}

	icons := components.Icons()

	connLabel := "本地服务"
	connTone := components.ToneOK
	connDotColor := p.OK
	if s.client != nil && s.client.IsMock() {
		connLabel = "沙盒演示"
		connTone = components.ToneWarn
		connDotColor = p.Warn
	} else if s.Freshness == "disconnected" || s.LastError != "" {
		connTone = components.ToneDanger
		connDotColor = p.Danger
	}

	sidebarCol := ui.Column(c).Width(width).FillHeight().Shrink(0).Clip()
	if !vibrant {
		sidebarCol.Background(p.SidebarBg)
	}

	sidebarCol.Children(func() {
		ui.Row(c).FillWidth().Height(topInset).DragWindow()

		if s.SidebarCollapsed {
			s.renderCollapsedSidebar(c, p, alertCount, connLabel, connDotColor)
			return
		}

		// Expanded Brand Header
		ui.Row(c).FillWidth().Padding(4, 14, 18, 16).Gap(10).AlignItems(ui.Center).DragWindow().Children(func() {
			if s.logoBitmap != nil {
				ui.Image(c, s.logoBitmap).Size(32, 32).Radius(8).Border(1, p.Line).Label("JINX Logo")
			}
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, "JINX 运营监看台").
					Font(theme.SerifFont).FontSize(15).FontWeight(600).LetterSpacing(0.4).
					TextColor(p.Text).SingleLine()
				ui.Text(c, "AI 渠道值守与互动中心").
					FontSize(11).TextColor(p.CanvasMuted).SingleLine()
			})
			if components.IconAction(c, p, "sidebar_toggle", "sidebar.left", icons.SidebarLeft, "收起侧边栏", false).Clicked() {
				s.ToggleSidebar()
			}
		})

		// Clean 4-item navigation with brand wash preserved when window is unfocused (MG-17)
		sbTheme := *c.Theme()
		sbTheme.SurfacePressed = p.Wash
		themed := ui.Themed(c, &sbTheme).Grow(1).FillWidth()
		if vibrant {
			themed.Background(ui.Transparent)
		} else {
			themed.Background(p.SidebarBg)
		}
		themed.Children(func() {
			sb := ui.Sidebar(c, &s.ActiveView, func() {
				ui.SidebarItem(c, ViewOverview, icons.Overview, "运营总览").Children(func() {
					if alertCount > 0 {
						ui.Badge(c, fmt.Sprintf("%d", alertCount)).FontFeatures("tnum")
					}
				})
				ui.SidebarItem(c, ViewFeed, icons.Message, "互动明细")
				ui.SidebarItem(c, ViewTargets, icons.Sliders, "监控管理")
				ui.SidebarItem(c, ViewSettings, icons.Settings, "系统与设置")
			}).Grow(1).FillWidth()
			if vibrant {
				sb.Background(ui.Transparent)
			} else {
				sb.Background(p.SidebarBg)
			}
		})

		// Quiet sidebar footer connection pill (no raw URLs)
		components.InsetRule(c, p)
		ui.Box(c).FillWidth().Padding(12).Children(func() {
			btn := ui.ButtonBase(c.Key("sidebar_conn_pill")).FillWidth().Padding(9, 12).Radius(8).
				Background(p.CardBg).Border(1, p.Border).
				Justify(ui.SpaceBetween).AlignItems(ui.Center).
				Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(connLabel)
			if btn.Pressed() {
				btn.Background(p.SurfacePressed).Border(1, p.BorderStrong)
			} else if btn.Hovered() {
				btn.Background(p.SurfaceHover).Border(1, p.BorderStrong)
			}
			btn.Children(func() {
				components.StatusPill(c, p, connLabel, connTone)
				components.SFIcon(c, "chevron.right", icons.ChevronRight, 13, p.TextMuted)
			})
			if components.ButtonPolish(btn).Clicked() {
				s.OpenConnectionModal()
			}
		})
	})
}

func (s *Store) renderCollapsedSidebar(c *ui.Context, p theme.Palette, alertCount int, connLabel string, connDotColor ui.Color) {
	icons := components.Icons()

	// Centered Logo + Expand toggle
	ui.Column(c).FillWidth().Padding(4, 0, 14, 0).Gap(10).AlignItems(ui.Center).DragWindow().Children(func() {
		if s.logoBitmap != nil {
			ui.Image(c, s.logoBitmap).Size(32, 32).Radius(8).Border(1, p.Line).Label("JINX Logo")
		}
		if components.IconAction(c, p, "sidebar_toggle", "sidebar.left", icons.SidebarLeft, "展开侧边栏", false).Clicked() {
			s.ToggleSidebar()
		}
	})

	// 4 compact icon rail nav items
	navItems := []struct {
		id       string
		sfName   string
		fallback *ui.SVG
		title    string
		hasDot   bool
	}{
		{ViewOverview, "square.grid.2x2", icons.Overview, "运营总览", alertCount > 0},
		{ViewFeed, "bubble.left.and.bubble.right", icons.Message, "互动明细", false},
		{ViewTargets, "slider.horizontal.3", icons.Sliders, "监控管理", false},
		{ViewSettings, "gearshape", icons.Settings, "系统与设置", false},
	}

	ui.Column(c).Grow(1).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
		for _, item := range navItems {
			active := s.ActiveView == item.id
			btn := ui.ButtonBase(c.Key("rail_nav_"+item.id)).
				Size(44, 40).Radius(10).
				AlignItems(ui.Center).Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Role(ui.RoleButton).Label(item.title)
			iconCol := p.TextSecondary
			if active {
				btn.Background(p.Wash)
				iconCol = p.Accent
			} else if btn.Pressed() {
				btn.Background(p.SurfacePressed)
			} else if btn.Hovered() {
				btn.Background(p.SurfaceHover)
			} else {
				btn.Background(ui.Transparent)
			}
			if c.Preferences().Hover() {
				btn.Tooltip(item.title)
			}
			btn.Children(func() {
				components.SFIcon(c, item.sfName, item.fallback, 17, iconCol)
				if item.hasDot {
					ui.Box(c).Absolute().Top(7).Right(8).Size(6, 6).Radius(999).Background(p.Danger)
				}
			})
			if components.ButtonPolish(btn).Clicked() {
				s.ActiveView = item.id
			}
		}
	})

	// Compact connection status dot at bottom
	components.InsetRule(c, p)
	ui.Box(c).FillWidth().PaddingY(12).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		btn := ui.ButtonBase(c.Key("sidebar_conn_pill")).
			Size(36, 36).Radius(8).
			Background(ui.Transparent).
			AlignItems(ui.Center).Justify(ui.Center).
			Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(connLabel)
		if btn.Pressed() {
			btn.Background(p.SurfacePressed)
		} else if btn.Hovered() {
			btn.Background(p.SurfaceHover)
		}
		if c.Preferences().Hover() {
			btn.Tooltip(connLabel)
		}
		btn.Children(func() {
			ui.Box(c).Size(8, 8).Radius(999).Background(connDotColor)
		})
		if components.ButtonPolish(btn).Clicked() {
			s.OpenConnectionModal()
		}
	})
}

func (s *Store) renderTopBar(c *ui.Context, p theme.Palette, barH float32) {
	icons := components.Icons()
	syncLabel, syncTone := s.LiveSyncLabel()

	ui.Row(c).Absolute().Top(0).Left(0).Right(0).Height(barH).
		PaddingX(24).Gap(12).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).
		DragWindow().Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, s.activeViewTitle()).
				Font(theme.SerifFont).FontSize(22).FontWeight(600).LetterSpacing(0.4).
				TextColor(p.Text).SingleLine()
			components.StatusPill(c, p, syncLabel, syncTone)
		})

		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if s.ActiveView == ViewOverview || s.ActiveView == ViewFeed {
				rangeIdx := s.TimeRangeIdx
				seg := components.SegmentedControl(c, p, "top_time_range", &rangeIdx, s.Busy, "今日", "近 7 天", "累计")
				if seg.Changed() {
					s.SetTimeRange(c, rangeIdx)
				}
			}

			if components.RefreshButton(c, p, "top_refresh", s.Busy).Disabled(s.Busy).Clicked() {
				s.TriggerRefresh(c)
			}

			themeLabel := "深色"
			themeSF := "moon"
			themeIcon := icons.Moon
			if s.DarkMode {
				themeLabel = "浅色"
				themeSF = "sun.max"
				themeIcon = icons.Sun
			}
			themeBtn := components.GhostButton(c, p, "top_theme_toggle", "").Label(themeLabel)
			themeBtn.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					components.SFIcon(c, themeSF, themeIcon, 14, p.TextSecondary)
					ui.Text(c, themeLabel).FontSize(12.5).FontWeight(500).TextColor(p.TextSecondary).SingleLine()
				})
			})
			if themeBtn.Clicked() {
				s.DarkMode = !s.DarkMode
				s.themeExplicit = true
			}
		})
	})
}

// renderExternalLinkBtn renders a crisp external-link button wired to our
// testable openExternalURL hook without propagating clicks to parent cards.
func (s *Store) renderExternalLinkBtn(c *ui.Context, p theme.Palette, key, label, rawURL string) bool {
	if _, err := components.ValidateExternalURL(rawURL); err != nil {
		return false
	}
	text := nonEmptyOr(label, "打开原页面")
	btn := ui.ButtonBase(c.Key(key)).
		PaddingX(10).PaddingY(5).Gap(5).Radius(8).
		Background(p.Wash).Border(1, p.Accent.Alpha(0.28)).
		AlignItems(ui.Center).Shrink(0).
		Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(text)
	if btn.Pressed() {
		btn.Background(p.Accent.Alpha(0.22)).Border(1, p.Accent.Alpha(0.55))
	} else if btn.Hovered() {
		btn.Background(p.Accent.Alpha(0.16)).Border(1, p.Accent.Alpha(0.48))
	}
	btn.Children(func() {
		components.SFIcon(c, "arrow.up.right.square", components.Icons().ExternalLink, 12, p.AccentText)
		ui.Text(c, text).FontSize(11.5).FontWeight(500).TextColor(p.AccentText).SingleLine()
	})
	if components.ButtonPolish(btn).Clicked() {
		if err := openExternalURL(rawURL); err != nil {
			s.showToast(c, "无法打开链接："+err.Error())
		}
		return true
	}
	return false
}

func (s *Store) renderModals(c *ui.Context, p theme.Palette) {
	// 1. Single-step Confirmation Modal ONLY for 试运行 → 正式对外发信
	if ui.Modal(c, &s.LiveConfirmOpen, func() {
		components.ElevatedCard(p, ui.Column(c).Width(460).Padding(24).Gap(16)).Children(func() {
			ui.Text(c, "确认开启正式对外发信").FontSize(16).FontWeight(600).TextColor(p.Text)
			if s.LiveConfirmTargetName != "" {
				components.KVRow(c, p, "生效对象", s.LiveConfirmTargetName)
			}
			components.AlertBanner(c, p, components.ToneWarn,
				"即将切换为正式对外发信",
				"开启后 AI 将直接向真实用户发出回复，确认开启吗？")

			ui.Checkbox(c.Key("confirm_live_send_cb"), &s.LiveConfirmChecked, "我已确认，允许 AI 直接向真实用户发出回复")

			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				if components.SecondaryButton(c, "live_confirm_cancel", "取消").Clicked() {
					s.LiveConfirmOpen = false
					s.LiveConfirmChecked = false
					s.LiveConfirmPlan = nil
				}
				if components.PrimaryButton(c, "live_confirm_apply", "确认开启正式发信").Disabled(!s.LiveConfirmChecked || s.Busy).Clicked() {
					s.ConfirmEnableLiveSend(c)
				}
			})
		})
	}).Dismissed() {
		s.LiveConfirmChecked = false
		s.LiveConfirmPlan = nil
	}

	// 2. Data Source Connection Modal
	if ui.Modal(c, &s.ConnModalOpen, func() {
		components.ElevatedCard(p, ui.Column(c).Width(460).Padding(24).Gap(14)).Children(func() {
			ui.Text(c, "数据源连接设置").FontSize(16).FontWeight(600).TextColor(p.Text)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				components.SegmentedControl(c, p, "conn_mode", &s.ConnMode, false, "本地服务", "沙盒演示")
			})
			if s.ConnMode == 0 {
				ui.Field(c, "本地服务地址", func() {
					ui.TextInput(c.Key("conn_api_url"), &s.ConnAPIURL).Placeholder("http://127.0.0.1:8090").FillWidth()
				}).Description("仅连接本机运行的服务，保障账号与数据安全。").Error(s.ConnModalErr)
			} else {
				ui.Field(c, "演示场景", func() {
					ui.Select(c.Key("conn_scenario"), &s.ConnScenario, []string{"标准演示", "维护与降级演示", "配置冲突演示", "待核对异常演示"})
				}).Description("离线模拟数据，不会影响任何真实账号或群聊。")
			}
			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				if components.SecondaryButton(c, "conn_cancel", "取消").Clicked() {
					s.ConnModalOpen = false
					s.ConnModalErr = ""
				}
				if components.PrimaryButton(c, "conn_apply", "应用连接").Disabled(s.Busy).Clicked() {
					s.ApplyConnectionSettings(c)
				}
			})
		})
	}).Dismissed() {
		s.ConnModalErr = ""
	}

	// 3. Historical Config Snapshot Modal (opened only from collapsible diagnostics)
	ui.Modal(c, &s.SnapshotModalOpen, func() {
		components.ElevatedCard(p, ui.Column(c).Width(560).Padding(24).Gap(14)).Children(func() {
			ui.Text(c, "当时的生效配置快照").FontSize(16).FontWeight(600).TextColor(p.Text)
			if s.SnapshotMissingReason != "" {
				components.AlertBanner(c, p, components.ToneWarn, "快照暂不可用", s.SnapshotMissingReason)
			}
			if snap := s.ActiveSnapshot; snap != nil {
				components.DataList(c, p, func() {
					components.KVRow(c, p, "目标对象", s.ContainerDisplayName(snap.Group.ID, snap.Group.Label))
					components.KVRow(c, p, "记录时间", components.FormatLocalDateTime(&snap.CapturedAt))
				})
				components.SubtlePanel(p, ui.Scroll(c).MaxHeight(240).FillWidth().Padding(12)).Children(func() {
					components.DataList(c, p, func() {
						for k, fv := range snap.Fields {
							components.KVRow(c, p, components.FieldPathLabel(k), components.FormatAnyValueCN(fv.Effective))
						}
					})
				})
			}
			ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
				if components.SecondaryButton(c, "snap_close", "关闭").Clicked() {
					s.SnapshotModalOpen = false
				}
			})
		})
	})

	// 4. Service Lifecycle Confirmation Modal (Advanced Ops only)
	if ui.Modal(c, &s.ServicePlanModalOpen, func() {
		components.ElevatedCard(p, ui.Column(c).Width(480).Padding(24).Gap(14)).Children(func() {
			ui.Text(c, "确认服务操作").FontSize(16).FontWeight(600).TextColor(p.Text)
			if sp := s.ActiveServicePlan; sp != nil {
				components.DataList(c, p, func() {
					components.KVRow(c, p, "目标组件", components.ServiceDisplayName(sp.ServiceID))
					components.KVRow(c, p, "操作类型", components.ServiceActionLabel(sp.Kind))
					if sp.DrainRequired {
						components.KVRow(c, p, "排空方式", components.DrainScopeLabel(sp.DrainScope))
					}
				})
				for _, blk := range sp.Blockers {
					components.AlertBanner(c, p, components.ToneDanger, "暂不可执行", blk.Message)
				}
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if components.SecondaryButton(c, "svc_plan_cancel", "取消").Clicked() {
						s.ServicePlanModalOpen = false
						s.ActiveServicePlan = nil
					}
					if components.PrimaryButton(c, "svc_plan_exec", "确认执行").Disabled(!sp.Eligible || s.Busy).Clicked() {
						s.ExecuteServicePlan(c)
					}
				})
			}
		})
	}).Dismissed() {
		s.ActiveServicePlan = nil
	}

	// 5. Rollback Confirmation Modal (Advanced Ops only)
	if ui.Modal(c, &s.ChangePlanModalOpen, func() {
		components.ElevatedCard(p, ui.Column(c).Width(560).Padding(24).Gap(14)).Children(func() {
			ui.Text(c, "确认恢复历史配置版本").FontSize(16).FontWeight(600).TextColor(p.Text)
			if plan := s.ActivePlan; plan != nil {
				if s.PublishConflict != "" {
					components.AlertBanner(c, p, components.ToneDanger, "配置已变更", s.PublishConflict)
				}
				components.SubtlePanel(p, ui.Scroll(c).MaxHeight(220).FillWidth().Padding(12)).Children(func() {
					components.DataList(c, p, func() {
						if len(plan.Changes) == 0 {
							ui.Text(c, "未检测到配置差异。").FontSize(12).TextColor(p.TextMuted)
						}
						for i, ch := range plan.Changes {
							ui.Column(c).Key(i).PaddingY(6).Gap(2).Children(func() {
								ui.Text(c, components.FieldPathLabel(ch.Path)).FontSize(12).FontWeight(600).TextColor(p.Text)
								ui.Text(c, fmt.Sprintf("%s → %s", components.FormatAnyValueCN(ch.Before), components.FormatAnyValueCN(ch.After))).FontSize(11.5).TextColor(p.TextMuted)
							})
						}
					})
				})
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if components.SecondaryButton(c, "plan_close", "取消").Clicked() {
						s.ChangePlanModalOpen = false
						s.ActivePlan = nil
						s.PublishConflict = ""
					}
					if s.PublishConflict != "" {
						if components.PrimaryButton(c, "plan_reload", "刷新最新配置").Clicked() {
							s.ChangePlanModalOpen = false
							s.ActivePlan = nil
							s.PublishConflict = ""
							s.TriggerRefresh(c)
						}
					} else {
						if components.PrimaryButton(c, "plan_publish", "确认恢复").Disabled(s.Busy).Clicked() {
							s.PublishActivePlan(c)
						}
					}
				})
			}
		})
	}).Dismissed() {
		s.ActivePlan = nil
		s.PublishConflict = ""
	}
}

func monitorPlatformTone(platform string) components.Tone {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "wechat":
		return components.ToneOK
	case "bilibili":
		return components.ToneInfo
	case "v2ex":
		return components.ToneWarn
	default:
		return components.ToneNeutral
	}
}

func monitorItemStatusLabel(it client.MonitorItem) (string, components.Tone) {
	if it.Delivery == "unknown" {
		return "待核对", components.ToneDanger
	}
	switch strings.ToLower(strings.TrimSpace(it.Category)) {
	case "replied":
		return "AI 已回复", components.ToneOK
	case "dry_run":
		return "试运行预览", components.ToneWarn
	case "forwarded":
		return "跨平台转告", components.ToneInfo
	case "failed":
		return "异常待核对", components.ToneDanger
	case "silent":
		return "已静默忽略", components.ToneNeutral
	default:
		return components.MonitorCategoryLabel(it.Category), components.ToneNeutral
	}
}

func primaryUserSummary(it client.MonitorItem) (sender, content string) {
	if len(it.Messages) == 0 {
		return "", nonEmptyOr(it.Reason, "—")
	}
	m := it.Messages[0]
	return m.SenderName, m.Content
}

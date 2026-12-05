package app

import (
	"fmt"
	"strings"
	"time"

	"jinx-desktop/client"
	"jinx-desktop/components"
	"jinx-desktop/theme"

	"github.com/egoist/mygo/ui"
)

func (s *Store) renderFeedView(c *ui.Context, p theme.Palette) {
	hasFilters := s.FeedPlatformFilter != "全部渠道" || s.FeedTargetID != "" || strings.TrimSpace(s.FeedQuery) != ""

	ui.Column(c).FillWidth().Gap(16).Children(func() {
		// 1. Instant Segmented Filter Bar + Compact Filter Row
		components.Card(c, p, "", func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
					tab := s.FeedTab
					seg := components.SegmentedControl(c, p, "feed_category_seg", &tab, s.Busy,
						"AI 已回复", "精选线索", "试运行预览", "全部互动", "异常待核对")
					if seg.Changed() {
						s.FeedTab = tab
						s.ReloadFeed(c)
					}
					if s.MonitorFeed != nil {
						ui.Row(c).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
							if s.Busy {
								components.LoadingDots(c, p, "加载中")
							}
							ui.Text(c, fmt.Sprintf("共 %d 条记录", s.MonitorFeed.Total)).
								FontSize(12).FontFeatures("tnum").TextColor(p.TextMuted).SingleLine()
						})
					}
				})

				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					platSel := ui.Select(c.Key("feed_platform_sel"), &s.FeedPlatformFilter, []string{"全部渠道", "微信群", "B站", "V2EX"}).Width(124)
					if platSel.Changed() {
						s.ReloadFeed(c)
					}

					targetOpts, labelToID := s.FeedTargetOptions()
					if _, ok := labelToID[s.FeedTargetLabel]; !ok {
						s.FeedTargetLabel = "全部目标"
						s.FeedTargetID = ""
					}
					targetSel := ui.Select(c.Key("feed_target_sel"), &s.FeedTargetLabel, targetOpts).Width(220)
					if targetSel.Changed() {
						s.FeedTargetID = labelToID[s.FeedTargetLabel]
						s.ReloadFeed(c)
					}

					qInput := ui.TextInput(c.Key("feed_search_input"), &s.FeedQuery).
						Placeholder("搜索原评论、AI 回复或群/视频名").Grow(1)
					if qInput.Submitted() {
						s.ReloadFeed(c)
					}

					if components.SecondaryButton(c, "feed_search_btn", "搜索").Disabled(s.Busy).Clicked() {
						s.ReloadFeed(c)
					}
					if hasFilters {
						if components.GhostButton(c, p, "feed_reset_btn", "重置").Clicked() {
							s.FeedPlatformFilter = "全部渠道"
							s.FeedTargetLabel = "全部目标"
							s.FeedTargetID = ""
							s.FeedQuery = ""
							s.ReloadFeed(c)
						}
					}
				})
			})
		})

		// 2. Scannable Interaction Cards (strict badge diet: max 2-3 badges per card)
		if s.MonitorFeed == nil {
			components.FeedSkeleton(c, p, 4)
			return
		}
		if len(s.MonitorFeed.Items) == 0 {
			components.Card(c, p, "", func() {
				actionLabel := ""
				var onAction func()
				subtitle := "切换时间范围或稍后刷新查看最新互动"
				if hasFilters {
					actionLabel = "清除筛选"
					subtitle = "可清除当前渠道、目标或关键词筛选以查看全部记录"
					onAction = func() {
						s.FeedPlatformFilter = "全部渠道"
						s.FeedTargetLabel = "全部目标"
						s.FeedTargetID = ""
						s.FeedQuery = ""
						s.ReloadFeed(c)
					}
				}
				components.EmptyState(c, p, "tray", components.Icons().Tray, "当前筛选条件下暂无互动记录", subtitle, actionLabel, onAction)
			})
			return
		}

		ui.Column(c).FillWidth().Gap(12).Children(func() {
			for i, it := range s.MonitorFeed.Items {
				s.renderFeedCard(c, p, i, it)
			}
		})
	})
}

func (s *Store) renderFeedCard(c *ui.Context, p theme.Palette, idx int, it client.MonitorItem) {
	statusText, statusTone := monitorItemStatusLabel(it)
	selected := s.FeedDrawerOpen && s.SelectedFeedItem != nil && s.SelectedFeedItem.ID == it.ID

	linkClicked := false
	card := components.SurfaceCard(p, ui.Column(c).Key(fmt.Sprintf("feed_card_%d_%s", idx, it.ID)).FillWidth().
		Padding(16, 18).Gap(10).
		Cursor(ui.CursorPointer))
	if selected {
		card.Border(1.5, p.Accent)
	} else if card.Hovered() {
		card.Border(1, p.BorderStrong)
	}

	card.Children(func() {
		// Row 1: Platform tag + Container Name + External Link + Status pill + Time (max 2 badges!)
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Row(c).Grow(1).Gap(8).AlignItems(ui.Center).Children(func() {
				components.TagPill(c, p, components.PlatformLabel(it.Platform), monitorPlatformTone(it.Platform))
				ui.Text(c, nonEmptyOr(it.ContainerName, s.ContainerDisplayName(it.SourceContainerID, ""))).
					FontSize(13.5).FontWeight(600).TextColor(p.Text).SingleLine()
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				if it.SourceURL != "" {
					extLabel := "打开原帖"
					if strings.ToLower(it.Platform) == "bilibili" {
						extLabel = "打开原视频"
					}
					if s.renderExternalLinkBtn(c, p, fmt.Sprintf("feed_ext_%d_%s", idx, it.ID), extLabel, it.SourceURL) {
						linkClicked = true
					}
				}
				components.StatusPill(c, p, statusText, statusTone)
				ui.Text(c, components.FormatLocalDateTime(&it.OccurredAt)).FontSize(11.5).FontFeatures("tnum").TextColor(p.TextMuted).SingleLine()
			})
		})

		// Row 2: Original user comment(s)
		if len(it.Messages) > 0 {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				for mi, m := range it.Messages {
					if mi >= 2 {
						ui.Text(c, fmt.Sprintf("另有 %d 条上下文消息，点击查看完整对话", len(it.Messages)-2)).
							FontSize(11.5).FontFeatures("tnum").TextColor(p.TextMuted)
						break
					}
					prefix := ""
					if strings.TrimSpace(m.SenderName) != "" {
						prefix = m.SenderName + "："
					}
					ui.Text(c, prefix+m.Content).FontSize(12.5).TextColor(p.TextSecondary)
				}
			})
		} else if it.Reason != "" {
			ui.Text(c, it.Reason).FontSize(12.5).TextColor(p.TextSecondary)
		}

		// Row 3: AI Reply Block with subtle left accent bar
		if strings.TrimSpace(it.ReplyText) != "" {
			accentColor := p.Accent
			replyTitle := "AI 已回复"
			if it.Category == "dry_run" {
				accentColor = p.Warn
				replyTitle = "试运行生成（未发出）"
			} else if it.Category == "forwarded" {
				accentColor = p.Info
				replyTitle = "跨平台转告"
			}
			ui.Row(c).FillWidth().Gap(10).Padding(10, 12).Radius(8).Background(p.SubtleBg).Border(1, p.Line).AlignItems(ui.Stretch).Children(func() {
				ui.Box(c).Width(3).Radius(2).Background(accentColor)
				ui.Column(c).Grow(1).Gap(3).Children(func() {
					ui.Text(c, replyTitle).FontSize(11).FontWeight(600).TextColor(accentColor)
					ui.Text(c, it.ReplyText).FontSize(12.5).TextColor(p.Text)
				})
			})
		}
	})

	if components.ButtonPolish(card).Clicked() && !linkClicked {
		s.OpenFeedItemDrawer(c, it)
	}
}

func (s *Store) renderConversationDrawer(c *ui.Context, p theme.Palette) {
	item := s.SelectedFeedItem
	if item == nil {
		s.FeedDrawerOpen = false
		return
	}

	title := nonEmptyOr(item.ContainerName, s.ContainerDisplayName(item.SourceContainerID, ""))
	subtitle := fmt.Sprintf("%s · %s", components.HumanPlatformLabel(item.Platform), components.FormatLocalFullTime(&item.OccurredAt))
	statusText, statusTone := monitorItemStatusLabel(*item)

	components.Drawer(c, p, "conv_drawer", &s.FeedDrawerOpen, 640, title, subtitle, func() {
		components.StatusPill(c, p, statusText, statusTone)
		if item.SourceURL != "" {
			extLabel := "打开原帖"
			if strings.ToLower(item.Platform) == "bilibili" {
				extLabel = "打开原视频"
			}
			s.renderExternalLinkBtn(c, p, "drawer_open_source_url", extLabel, item.SourceURL)
		}
	}, func() {
		ui.Column(c).FillWidth().Gap(16).Children(func() {
			// Safety invariant for unknown delivery: prominent human warning, NO resend button!
			if item.Delivery == "unknown" {
				components.AlertBanner(c, p, components.ToneDanger,
					"发送结果暂未确认",
					"发送结果暂未确认，请先去原页面核对，避免重复发送。")
			}

			// 1. Conversation Bubbles
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				ui.Text(c, "完整对话内容").FontSize(13).FontWeight(600).TextColor(p.Text)
				if len(item.Messages) == 0 {
					components.ConversationBubble(c, p, "原始消息", "", components.FormatLocalClock(&item.OccurredAt), nonEmptyOr(item.Reason, "未记录原始消息正文"), false)
				} else {
					for _, msg := range item.Messages {
						clock := ""
						if msg.Timestamp > 0 {
							t := time.Unix(msg.Timestamp, 0)
							clock = components.FormatLocalClock(&t)
						}
						components.ConversationBubble(c, p, "用户消息", msg.SenderName, clock, msg.Content, false)
					}
				}

				if strings.TrimSpace(item.ReplyText) != "" {
					aiRole := "AI 已回复"
					if item.Category == "dry_run" {
						aiRole = "试运行生成（未发出）"
					} else if item.Category == "forwarded" {
						aiRole = "跨平台转告"
					}
					components.ConversationBubble(c, p, aiRole, "JINX AI", components.FormatLocalClock(&item.OccurredAt), item.ReplyText, true)
				}
			})

			// 2. Human Context Info (MG-06: SubtlePanel inside Drawer, NO shadowed Card!)
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, "处理说明").FontSize(13).FontWeight(600).TextColor(p.Text)
				components.SubtlePanel(p, ui.Column(c).FillWidth().Padding(12, 16)).Children(func() {
					components.DataList(c, p, func() {
						components.KVRow(c, p, "触发原因", nonEmptyOr(item.Reason, components.TriggerLabel(item.Trigger)))
						components.KVRow(c, p, "送达状态", humanDeliveryStatus(*item))
						if item.TargetContainerID != "" && item.TargetContainerID != item.SourceContainerID {
							components.KVRow(c, p, "转告目标", s.ContainerDisplayName(item.TargetContainerID, ""))
						}
					})
				})
			})

			// 3. Collapsible Bottom: 高级排查信息 (collapsed by default)
			components.SubtlePanel(p, ui.Column(c).FillWidth().Padding(12, 14).Gap(10)).Children(func() {
				toggleLabel := "展开高级排查信息"
				if s.FeedDiagOpen {
					toggleLabel = "收起高级排查信息"
				}
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "高级排查信息").FontSize(12.5).FontWeight(600).TextColor(p.TextSecondary)
					if components.GhostButton(c, p, "drawer_toggle_diag", toggleLabel).Clicked() {
						s.FeedDiagOpen = !s.FeedDiagOpen
					}
				})

				if s.FeedDiagOpen {
					s.renderConversationDiagnostics(c, p, *item)
				}
			})
		})
	})
}

func renderMonoKVRow(c *ui.Context, p theme.Palette, key, value string) {
	ui.Row(c).FillWidth().Gap(12).PaddingY(4).AlignItems(ui.Start).Children(func() {
		ui.Text(c, key).Width(124).FontSize(12).TextColor(p.TextMuted)
		ui.Text(c, nonEmptyOr(value, "—")).Grow(1).Font("monospace").FontSize(12).FontFeatures("tnum").TextColor(p.Text)
	})
}

func (s *Store) renderConversationDiagnostics(c *ui.Context, p theme.Palette, item client.MonitorItem) {
	components.DataList(c, p, func() {
		renderMonoKVRow(c, p, "记录编号", nonEmptyOr(item.RunID, item.ID))
		renderMonoKVRow(c, p, "来源标识", item.SourceContainerID)
		if s.SelectedRun != nil {
			r := s.SelectedRun.Data.Run
			if r.DeliveryEvidence.SubmittedAt != nil {
				components.KVRow(c, p, "提交时间", components.FormatLocalFullTime(r.DeliveryEvidence.SubmittedAt))
			}
			if r.DeliveryEvidence.ConfirmedAt != nil {
				components.KVRow(c, p, "确认时间", components.FormatLocalFullTime(r.DeliveryEvidence.ConfirmedAt))
			}
		}
	})

	if s.SelectedRun == nil && item.RunID != "" {
		components.DetailSkeleton(c, p)
		return
	}

	if s.SelectedRun != nil {
		r := s.SelectedRun.Data.Run
		tl := s.SelectedRun.Data.Timeline
		if len(tl) > 0 {
			ui.Column(c).FillWidth().Gap(6).Padding(6, 0, 0, 0).Children(func() {
				ui.Text(c, "执行时间线").FontSize(12).FontWeight(600).TextColor(p.TextSecondary)
				for i, step := range tl {
					ui.Row(c).Key(i).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Row(c).Grow(1).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(5, 5).Radius(999).Background(p.Accent).Shrink(0)
							ui.Text(c, components.TimelineSummaryCN(step)).FontSize(11.5).TextColor(p.TextSecondary)
						})
						ui.Text(c, components.FormatLocalClock(step.OccurredAt)).FontSize(11).FontFeatures("tnum").TextColor(p.TextMuted).SingleLine()
					})
				}
			})
		}

		// Actions: Snapshot + Block Delivery / Stop Execution (ONLY when available; NEVER blind resend on unknown!)
		ui.Row(c).FillWidth().Gap(8).Padding(8, 0, 0, 0).Children(func() {
			if r.ConfigSnapshotID != nil && *r.ConfigSnapshotID != "" {
				if components.SecondaryButton(c, "diag_open_snap", "查看当时配置快照").Disabled(s.Busy).Clicked() {
					s.OpenConfigSnapshot(c, *r.ConfigSnapshotID)
				}
			}
			if r.Actions.BlockDelivery.Supported && r.Actions.BlockDelivery.Enabled {
				if components.DangerButton(c, p, "diag_block_delivery", "拦截本次发送").Disabled(s.Busy).Clicked() {
					s.CancelRun(c, r, "block_delivery")
				}
			}
			if r.Actions.StopExecution.Supported && r.Actions.StopExecution.Enabled {
				if components.DangerButton(c, p, "diag_stop_exec", "停止本次处理").Disabled(s.Busy).Clicked() {
					s.CancelRun(c, r, "stop_execution")
				}
			}
		})
	}
}

func humanDeliveryStatus(it client.MonitorItem) string {
	switch it.Delivery {
	case "confirmed":
		return "已确认送达"
	case "submitted", "submitting":
		return "已提交发送，等待确认"
	case "blocked":
		if it.Category == "dry_run" {
			return "试运行模式，未对外发出"
		}
		return "已拦截，未对外发出"
	case "failed":
		return "发送失败"
	case "unknown":
		return "发送结果暂未确认，请先去原页面核对，避免重复发送"
	default:
		if it.Category == "silent" {
			return "已静默忽略，未发出"
		}
		return "未开始发送"
	}
}

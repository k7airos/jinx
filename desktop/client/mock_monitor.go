package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
)

func (m *MockClient) initMonitorData() {
	now := m.now
	v2exPoll := now.Add(-25 * time.Second)
	v2exLabel := "多平台社区评论自动化回复实战讨论"
	m.connectors["v2ex"] = ConnectorView{
		Platform:      "v2ex",
		Configured:    true,
		State:         "ready",
		Availability:  Availability{Supported: true, Enabled: true},
		DryRun:        ptrBool(false),
		Capabilities:  []string{"reply_text", "thread_reply"},
		Controls:      []string{"dry_run", "targets"},
		AccountID:     ptrStr("example_v2ex_acct"),
		ConnectorName: ptrStr("v2ex-demo-connector"),
		Targets: []ConnectorTargetView{
			{
				ContainerID: "v2ex:t-100001",
				Label:       &v2exLabel,
				URL:         ptrStr("https://www.v2ex.com/t/100001"),
				Source:      ptrStr("static"),
				Enabled:     true,
				Stats: &TargetStats{
					TotalFetched:   64,
					TotalForwarded: 19,
					TodayFetched:   9,
					TodayForwarded: 3,
					TodayDate:      now.Format("2006-01-02"),
					LastFetchedAt:  &v2exPoll,
				},
			},
		},
		LastPollAt:      &v2exPoll,
		ProtocolVersion: ptrInt(1),
		ObservedAt:      now,
	}

	m.searchTargets = []SearchTargetStatus{
		{Keyword: "效率工具", Order: "pubdate", MaxVideos: 5, Enabled: true},
		{Keyword: "AI 助手", Order: "click", MaxVideos: 5, Enabled: true},
	}

	m.forwardRules = []ForwardRule{
		{
			ID:                "fwd-v2ex-to-wechat",
			Enabled:           true,
			SourceContainerID: "v2ex:t-100001",
			TargetContainerID: "100001@chatroom",
			DryRun:            false,
			IncludeEcho:       false,
			Template:          "【V2EX 线索同步】{{sender}}：{{content}}",
		},
	}

	wx1Active := now.Add(-4 * time.Minute)
	wx2Active := now.Add(-18 * time.Minute)
	bili1Active := now.Add(-9 * time.Minute)
	bili2Active := now.Add(-42 * time.Minute)
	v2exActive := now.Add(-14 * time.Minute)

	m.monitorTargets = []MonitorTarget{
		{
			ContainerID:      "100001@chatroom",
			Platform:         "wechat",
			Name:             "产品体验交流群",
			Source:           "static",
			ScrapingEnabled:  true,
			AutoReplyEnabled: true,
			Paused:           false,
			DryRun:           false,
			StatsToday:       MonitorTargetStats{Fetched: 32, Useful: 14, Replied: 8, DryRun: 0, Forwarded: 3, Failed: 0, LastActiveAt: &wx1Active},
			StatsTotal:       MonitorTargetStats{Fetched: 412, Useful: 176, Replied: 94, DryRun: 4, Forwarded: 27, Failed: 1, LastActiveAt: &wx1Active},
			LastActiveAt:     &wx1Active,
			Rule: MonitorRuleSummary{
				TargetLabel:        "产品体验交流群",
				MentionOnly:        false,
				Tone:               "专业简洁、友好回应",
				ResponseGoal:       "及时解答产品使用疑问并收集高价值反馈",
				Scenario:           "support-qa",
				PromoKeywords:      []string{"试用", "下载", "定价"},
				KeywordBlocklist:   []string{"广告", "刷屏"},
				BlockedSenderIDs:   []string{},
				MaxReplyRunes:      400,
				ReplyWindowSec:     45,
				MaxRepliesInWindow: 2,
				PromoDailyCap:      2,
				PromoShadow:        false,
				Skills:             []string{"triage-checklist", "concise-reply"},
				Tools:              []string{"knowledge-lookup"},
				KnowledgeBases:     []string{"example-kb"},
			},
			CanToggleScrape: true,
			CanToggleReply:  true,
			CanDelete:       false,
		},
		{
			ContainerID:      "100002@chatroom",
			Platform:         "wechat",
			Name:             "VIP 客户答疑群",
			Source:           "static",
			ScrapingEnabled:  true,
			AutoReplyEnabled: true,
			Paused:           false,
			DryRun:           false,
			StatsToday:       MonitorTargetStats{Fetched: 19, Useful: 11, Replied: 6, DryRun: 1, Forwarded: 0, Failed: 0, LastActiveAt: &wx2Active},
			StatsTotal:       MonitorTargetStats{Fetched: 265, Useful: 148, Replied: 82, DryRun: 6, Forwarded: 0, Failed: 0, LastActiveAt: &wx2Active},
			LastActiveAt:     &wx2Active,
			Rule: MonitorRuleSummary{
				TargetLabel:        "VIP 客户答疑群",
				MentionOnly:        true,
				Tone:               "沉稳细致、重点明确",
				ResponseGoal:       "优先排查 VIP 客户问题并给出可落地操作步骤",
				Scenario:           "support-qa",
				PromoKeywords:      []string{},
				KeywordBlocklist:   []string{},
				BlockedSenderIDs:   []string{},
				MaxReplyRunes:      500,
				ReplyWindowSec:     60,
				MaxRepliesInWindow: 3,
				PromoDailyCap:      1,
				PromoShadow:        false,
				Skills:             []string{"triage-checklist"},
				Tools:              []string{"knowledge-lookup", "issue-summary"},
				KnowledgeBases:     []string{"example-kb", "example-faq"},
			},
			CanToggleScrape: true,
			CanToggleReply:  true,
			CanDelete:       false,
		},
		{
			ContainerID:      "bilibili:BV1example0001",
			Platform:         "bilibili",
			Name:             "MacOS 效率工具深度评测",
			URL:              "https://www.bilibili.com/video/BV1example0001",
			Source:           "static",
			ScrapingEnabled:  true,
			AutoReplyEnabled: true,
			Paused:           false,
			DryRun:           true,
			StatsToday:       MonitorTargetStats{Fetched: 18, Useful: 7, Replied: 0, DryRun: 4, Forwarded: 0, Failed: 0, LastActiveAt: &bili1Active},
			StatsTotal:       MonitorTargetStats{Fetched: 148, Useful: 53, Replied: 12, DryRun: 26, Forwarded: 0, Failed: 0, LastActiveAt: &bili1Active},
			LastActiveAt:     &bili1Active,
			Rule: MonitorRuleSummary{
				TargetLabel:        "MacOS 效率工具深度评测",
				MentionOnly:        false,
				Tone:               "轻松自然、有干货",
				ResponseGoal:       "识别有真实需求的评论并给出简洁帮助",
				Scenario:           "comment-helper",
				PromoKeywords:      []string{"快捷键", "安装包", "mac"},
				KeywordBlocklist:   []string{"引战"},
				BlockedSenderIDs:   []string{},
				MaxReplyRunes:      220,
				ReplyWindowSec:     120,
				MaxRepliesInWindow: 2,
				PromoDailyCap:      3,
				PromoShadow:        true,
				Skills:             []string{"concise-reply"},
				Tools:              []string{},
				KnowledgeBases:     []string{"example-faq"},
			},
			CanToggleScrape: true,
			CanToggleReply:  true,
			CanDelete:       true,
		},
		{
			ContainerID:      "bilibili:BV1example0002",
			Platform:         "bilibili",
			Name:             "AI 办公自动化实战演示",
			URL:              "https://www.bilibili.com/video/BV1example0002",
			Source:           "search",
			ScrapingEnabled:  true,
			AutoReplyEnabled: false,
			Paused:           false,
			DryRun:           true,
			StatsToday:       MonitorTargetStats{Fetched: 11, Useful: 4, Replied: 0, DryRun: 2, Forwarded: 0, Failed: 0, LastActiveAt: &bili2Active},
			StatsTotal:       MonitorTargetStats{Fetched: 92, Useful: 31, Replied: 5, DryRun: 15, Forwarded: 0, Failed: 0, LastActiveAt: &bili2Active},
			LastActiveAt:     &bili2Active,
			Rule: MonitorRuleSummary{
				TargetLabel:        "AI 办公自动化实战演示",
				MentionOnly:        false,
				Tone:               "真诚克制、避免硬广",
				ResponseGoal:       "筛选自动流转相关提问并演练拟回复",
				Scenario:           "comment-helper",
				PromoKeywords:      []string{"工作流", "自动回复"},
				KeywordBlocklist:   []string{},
				BlockedSenderIDs:   []string{},
				MaxReplyRunes:      200,
				ReplyWindowSec:     180,
				MaxRepliesInWindow: 1,
				PromoDailyCap:      2,
				PromoShadow:        true,
				Skills:             []string{"concise-reply"},
				Tools:              []string{},
				KnowledgeBases:     []string{"example-faq"},
			},
			CanToggleScrape: true,
			CanToggleReply:  true,
			CanDelete:       true,
		},
		{
			ContainerID:      "v2ex:t-100001",
			Platform:         "v2ex",
			Name:             "多平台社区评论自动化回复实战讨论",
			URL:              "https://www.v2ex.com/t/100001",
			Source:           "static",
			ScrapingEnabled:  true,
			AutoReplyEnabled: true,
			Paused:           false,
			DryRun:           false,
			StatsToday:       MonitorTargetStats{Fetched: 9, Useful: 5, Replied: 2, DryRun: 0, Forwarded: 3, Failed: 0, LastActiveAt: &v2exActive},
			StatsTotal:       MonitorTargetStats{Fetched: 64, Useful: 29, Replied: 14, DryRun: 3, Forwarded: 19, Failed: 0, LastActiveAt: &v2exActive},
			LastActiveAt:     &v2exActive,
			Rule: MonitorRuleSummary{
				TargetLabel:        "多平台社区评论自动化回复实战讨论",
				MentionOnly:        false,
				Tone:               "工程师风格、直奔要点",
				ResponseGoal:       "回答架构与部署问题，并将高意向线索同步至内部群",
				Scenario:           "community-chat",
				PromoKeywords:      []string{"部署", "开源", "方案"},
				KeywordBlocklist:   []string{},
				BlockedSenderIDs:   []string{},
				MaxReplyRunes:      360,
				ReplyWindowSec:     120,
				MaxRepliesInWindow: 2,
				PromoDailyCap:      2,
				PromoShadow:        false,
				Skills:             []string{"thread-context", "concise-reply"},
				Tools:              []string{"knowledge-lookup"},
				KnowledgeBases:     []string{"release-notes-demo"},
			},
			CanToggleScrape: true,
			CanToggleReply:  true,
			CanDelete:       true,
		},
	}

	m.monitorItems = []MonitorItem{
		// Today items (within 24h)
		{
			ID:                "mon-item-001",
			RunID:             "run-demo-001",
			OccurredAt:        now.Add(-4 * time.Minute),
			Platform:          "wechat",
			SourceContainerID: "100001@chatroom",
			TargetContainerID: "100001@chatroom",
			ContainerName:     "产品体验交流群",
			Trigger:           "mention",
			Category:          "replied",
			Outcome:           "replied",
			Delivery:          "confirmed",
			Useful:            true,
			Highlight:         true,
			Reason:            "命中产品试用与多平台配置咨询，已给出清晰指引并确认送达",
			Messages: []MonitorSourceMessage{
				{
					ID:         "msg-wx-101",
					SenderName: "陈林",
					Content:    "请问最新版支持把 B站评论和 V2EX 的线索统一汇总到一个面板里看吗？我们团队想先试用看看。",
					Timestamp:  now.Add(-5 * time.Minute).Unix(),
				},
			},
			ReplyText: "支持的！当前版本已经把微信群、B站视频评论区和 V2EX 帖子的动态统一聚合到监控看板，支持按平台筛选、只看精选线索以及一键演练预览。你可以先开启演练模式体验，确认回复风格后再放开正式发送。",
		},
		{
			ID:                "mon-item-002",
			RunID:             "run-demo-002",
			OccurredAt:        now.Add(-9 * time.Minute),
			Platform:          "bilibili",
			SourceContainerID: "bilibili:BV1example0001",
			TargetContainerID: "bilibili:BV1example0001",
			ContainerName:     "MacOS 效率工具深度评测",
			SourceURL:         "https://www.bilibili.com/video/BV1example0001",
			Trigger:           "keyword",
			Category:          "dry_run",
			Outcome:           "replied",
			Delivery:          "blocked",
			Useful:            true,
			Highlight:         true,
			Reason:            "演练模式已生成拟回复内容，未实际外发至评论区",
			Messages: []MonitorSourceMessage{
				{
					ID:         "msg-bili-201",
					SenderName: "效率控阿杰",
					Content:    "视频里演示的 macOS 本地监控面板太丝滑了，求问有没有 Apple Silicon 原生安装包？",
					Timestamp:  now.Add(-10 * time.Minute).Unix(),
				},
			},
			ReplyText: "有的，桌面端基于原生渲染构建，直接提供 Apple Silicon 版本，内存占用很低。安装后只需连上本地控制面就能实时查看各平台抓取与回复进度。",
		},
		{
			ID:                "mon-item-003",
			RunID:             "run-demo-004",
			OccurredAt:        now.Add(-14 * time.Minute),
			Platform:          "v2ex",
			SourceContainerID: "v2ex:t-100001",
			TargetContainerID: "100001@chatroom",
			ContainerName:     "多平台社区评论自动化回复实战讨论",
			SourceURL:         "https://www.v2ex.com/t/100001",
			Trigger:           "forward",
			Category:          "forwarded",
			Outcome:           "replied",
			Delivery:          "confirmed",
			Useful:            true,
			Highlight:         true,
			Reason:            "已按转发规则同步高意向社区讨论至「产品体验交流群」",
			Messages: []MonitorSourceMessage{
				{
					ID:         "msg-v2ex-301",
					SenderName: "dev_kyle",
					Content:    "我们也在找能同时盯 B站和 V2EX 评论区并带人工演练闸门的方案，楼主这套架构支持按单条视频随时启停吗？",
					Timestamp:  now.Add(-15 * time.Minute).Unix(),
				},
			},
			ReplyText: "【V2EX 线索同步】dev_kyle：我们也在找能同时盯 B站和 V2EX 评论区并带人工演练闸门的方案，楼主这套架构支持按单条视频随时启停吗？",
		},
		{
			ID:                "mon-item-004",
			RunID:             "run-demo-005",
			OccurredAt:        now.Add(-18 * time.Minute),
			Platform:          "wechat",
			SourceContainerID: "100002@chatroom",
			TargetContainerID: "100002@chatroom",
			ContainerName:     "VIP 客户答疑群",
			Trigger:           "mention",
			Category:          "replied",
			Outcome:           "replied",
			Delivery:          "confirmed",
			Useful:            true,
			Highlight:         false,
			Reason:            "VIP 客户排查回复已送达",
			Messages: []MonitorSourceMessage{
				{
					ID:         "msg-wx-102",
					SenderName: "周敏（企业版）",
					Content:    "@助手 刚才给某个群调整了回复字数上限，需要重启整个服务才能生效吗？",
					Timestamp:  now.Add(-19 * time.Minute).Unix(),
				},
			},
			ReplyText: "不需要重启服务。规则发布后控制面会自动热更新并完成回读校验，下一条进入窗口的消息就会立即按新的字数上限执行。",
		},
		{
			ID:                "mon-item-005",
			RunID:             "run-demo-006",
			OccurredAt:        now.Add(-42 * time.Minute),
			Platform:          "bilibili",
			SourceContainerID: "bilibili:BV1example0002",
			TargetContainerID: "bilibili:BV1example0002",
			ContainerName:     "AI 办公自动化实战演示",
			SourceURL:         "https://www.bilibili.com/video/BV1example0002",
			Trigger:           "batch",
			Category:          "silent",
			Outcome:           "silent",
			Delivery:          "not_started",
			Useful:            false,
			Highlight:         false,
			Reason:            "普通感叹评论，未达到触发阈值，已静默跳过",
			Messages: []MonitorSourceMessage{
				{
					ID:         "msg-bili-202",
					SenderName: "路人甲同学",
					Content:    "前排围观，三连支持一下！",
					Timestamp:  now.Add(-43 * time.Minute).Unix(),
				},
			},
		},
		// 7d items (2-5 days ago)
		{
			ID:                "mon-item-006",
			RunID:             "run-demo-007",
			OccurredAt:        now.Add(-48 * time.Hour),
			Platform:          "v2ex",
			SourceContainerID: "v2ex:t-100001",
			TargetContainerID: "v2ex:t-100001",
			ContainerName:     "多平台社区评论自动化回复实战讨论",
			SourceURL:         "https://www.v2ex.com/t/100001",
			Trigger:           "batch",
			Category:          "replied",
			Outcome:           "replied",
			Delivery:          "confirmed",
			Useful:            true,
			Highlight:         true,
			Reason:            "社区架构问答已回复并确认",
			Messages: []MonitorSourceMessage{
				{
					ID:         "msg-v2ex-302",
					SenderName: "ops_lin",
					Content:    "好奇你们怎么防止重复回复同一条评论的？重启进程之后状态会丢吗？",
					Timestamp:  now.Add(-48*time.Hour - time.Minute).Unix(),
				},
			},
			ReplyText: "所有投递动作都带幂等键并落盘本地状态库，同时记录每条目标的游标和覆盖开关；进程重启后会从持久化断点续接，不会重复回复旧评论。",
		},
		{
			ID:                "mon-item-007",
			RunID:             "run-demo-008",
			OccurredAt:        now.Add(-72 * time.Hour),
			Platform:          "bilibili",
			SourceContainerID: "bilibili:BV1example0001",
			TargetContainerID: "bilibili:BV1example0001",
			ContainerName:     "MacOS 效率工具深度评测",
			SourceURL:         "https://www.bilibili.com/video/BV1example0001",
			Trigger:           "keyword",
			Category:          "dry_run",
			Outcome:           "replied",
			Delivery:          "blocked",
			Useful:            true,
			Highlight:         false,
			Reason:            "演练模式预览，已记录拟回复内容",
			Messages: []MonitorSourceMessage{
				{
					ID:         "msg-bili-203",
					SenderName: "设计狮小羽",
					Content:    "请问这个工具支持暗色模式吗？晚上开着盯盘亮色太刺眼了。",
					Timestamp:  now.Add(-72*time.Hour - 2*time.Minute).Unix(),
				},
			},
			ReplyText: "支持的，顶部工具栏一键切换浅色/深色主题，采用低眩光中性灰阶配色，长时间盯盘也很舒适。",
		},
		{
			ID:                "mon-item-008",
			RunID:             "run-demo-009",
			OccurredAt:        now.Add(-96 * time.Hour),
			Platform:          "wechat",
			SourceContainerID: "100001@chatroom",
			TargetContainerID: "100001@chatroom",
			ContainerName:     "产品体验交流群",
			Trigger:           "batch",
			Category:          "replied",
			Outcome:           "replied",
			Delivery:          "confirmed",
			Useful:            true,
			Highlight:         false,
			Reason:            "常见问题自动答疑已确认送达",
			Messages: []MonitorSourceMessage{
				{
					ID:         "msg-wx-103",
					SenderName: "赵明",
					Content:    "群里如果只想在有人 @ 机器人的时候才回复，在哪里设置？",
					Timestamp:  now.Add(-96*time.Hour - time.Minute).Unix(),
				},
			},
			ReplyText: "在「监控目标」页找到对应微信群，点开「规则设置」勾选「仅 @ 提及触发」保存即可立即生效。",
		},
		// Older items (> 7d, visible in "all")
		{
			ID:                "mon-item-009",
			RunID:             "run-demo-010",
			OccurredAt:        now.Add(-12 * 24 * time.Hour),
			Platform:          "wechat",
			SourceContainerID: "100002@chatroom",
			TargetContainerID: "100002@chatroom",
			ContainerName:     "VIP 客户答疑群",
			Trigger:           "mention",
			Category:          "replied",
			Outcome:           "replied",
			Delivery:          "confirmed",
			Useful:            true,
			Highlight:         false,
			Reason:            "历史部署咨询已解决",
			Messages: []MonitorSourceMessage{
				{
					ID:         "msg-wx-104",
					SenderName: "林总",
					Content:    "@助手 本地控制面默认监听哪个地址？会不会暴露到公网？",
					Timestamp:  now.Add(-12*24*time.Hour - time.Minute).Unix(),
				},
			},
			ReplyText: "控制面严格限制仅监听本机回环地址（127.0.0.1），拒绝非本机连接与重定向，不会暴露到局域网或公网。",
		},
		{
			ID:                "mon-item-010",
			RunID:             "run-demo-011",
			OccurredAt:        now.Add(-15 * 24 * time.Hour),
			Platform:          "v2ex",
			SourceContainerID: "v2ex:t-100001",
			TargetContainerID: "100001@chatroom",
			ContainerName:     "多平台社区评论自动化回复实战讨论",
			SourceURL:         "https://www.v2ex.com/t/100001",
			Trigger:           "forward",
			Category:          "forwarded",
			Outcome:           "replied",
			Delivery:          "confirmed",
			Useful:            true,
			Highlight:         false,
			Reason:            "历史 V2EX 高价值评论已转发至产品群",
			Messages: []MonitorSourceMessage{
				{
					ID:         "msg-v2ex-303",
					SenderName: "indie_maker",
					Content:    "如果能把每日抓取和回复数据做成一页简洁的老板看板就完美了，不想每次都翻原始日志。",
					Timestamp:  now.Add(-15*24*time.Hour - time.Minute).Unix(),
				},
			},
			ReplyText: "【V2EX 线索同步】indie_maker：如果能把每日抓取和回复数据做成一页简洁的老板看板就完美了，不想每次都翻原始日志。",
		},
	}

	if m.scenario == "degraded" || m.scenario == "unknown-delivery" {
		m.monitorItems = append([]MonitorItem{
			{
				ID:                "mon-item-unknown",
				RunID:             "run-demo-003",
				OccurredAt:        now.Add(-2 * time.Minute),
				Platform:          "wechat",
				SourceContainerID: "100001@chatroom",
				TargetContainerID: "100001@chatroom",
				ContainerName:     "产品体验交流群",
				Trigger:           "mention",
				Category:          "failed",
				Outcome:           "unknown",
				Delivery:          "unknown",
				Useful:            true,
				Highlight:         false,
				Reason:            "AI 已生成回复，但发送回执状态未知（delivery=unknown），请核查群内是否已发出后再决定是否补发",
				Messages: []MonitorSourceMessage{
					{
						ID:         "msg-wx-199",
						SenderName: "王涛",
						Content:    "@助手 刚才导出本月统计报告的时候提示超时了，麻烦看下是不是队列堵住了？",
						Timestamp:  now.Add(-3 * time.Minute).Unix(),
					},
				},
				ReplyText: "已为你检查当前任务队列，导出请求因上游短暂波动未能及时收到回执，建议稍候 1 分钟重试或直接查看本地快照。",
			},
		}, m.monitorItems...)
	}

	// Initialize execution snapshot
	groups := make(map[string]Routing, len(m.routing))
	for gid, gr := range m.routing {
		groups[gid] = gr.Routing
	}
	policies := make(map[string]Policy, len(m.perms))
	for gid, gp := range m.perms {
		policyID := "default"
		if gr, ok := m.routing[gid]; ok && gr.Routing.PolicyID != "" {
			policyID = gr.Routing.PolicyID
		}
		policies[policyID] = gp.Policy
	}
	m.execSnapshot = ExecutionSnapshot{
		Revision: fmt.Sprintf("exec-rev-%d", m.revNum),
		Config: ExecutionConfig{
			SchemaVersion: SchemaVersion,
			Groups:        groups,
			Profiles: map[string]string{
				"100001@chatroom":         "support-default",
				"100002@chatroom":         "vip-care",
				"bilibili:BV1example0001": "comment-helper",
			},
			Policies: policies,
		},
	}
}

func normalizeMonitorRange(rangeKey string) string {
	switch strings.ToLower(strings.TrimSpace(rangeKey)) {
	case "7d":
		return "7d"
	case "all":
		return "all"
	default:
		return "today"
	}
}

func (m *MockClient) monitorItemsForRangeLocked(rangeKey string) []MonitorItem {
	rk := normalizeMonitorRange(rangeKey)
	var cutoff time.Time
	switch rk {
	case "today":
		cutoff = m.now.Add(-24 * time.Hour)
	case "7d":
		cutoff = m.now.Add(-7 * 24 * time.Hour)
	}
	out := make([]MonitorItem, 0, len(m.monitorItems))
	for _, it := range m.monitorItems {
		if !cutoff.IsZero() && it.OccurredAt.Before(cutoff) {
			continue
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].OccurredAt.After(out[j].OccurredAt)
	})
	return out
}

func (m *MockClient) GetMonitorOverview(ctx context.Context, rangeKey string) (MonitorOverview, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rk := normalizeMonitorRange(rangeKey)
	items := m.monitorItemsForRangeLocked(rk)

	// Scale base fetched counts distinctly across today / 7d / all so KPI cards always show realistic progression.
	rangeMult := 1
	switch rk {
	case "7d":
		rangeMult = 4
	case "all":
		rangeMult = 11
	}

	var kpi MonitorKPI
	kpi.GlobalPaused = m.controls.Global.Paused

	// Count active targets & compute per-platform summaries
	type platAcc struct {
		summary PlatformSummary
	}
	plats := map[string]*platAcc{
		"wechat": {
			summary: PlatformSummary{
				Platform:   "wechat",
				Label:      "微信群",
				Online:     m.scenario != "degraded",
				DryRun:     ptrBool(false),
				Configured: true,
				StatusText: "运行中",
			},
		},
		"bilibili": {
			summary: PlatformSummary{
				Platform:   "bilibili",
				Label:      "B站评论区",
				Online:     true,
				DryRun:     ptrBool(m.biliDryRun),
				Configured: true,
				StatusText: "运行中",
			},
		},
		"v2ex": {
			summary: PlatformSummary{
				Platform:   "v2ex",
				Label:      "V2EX 社区",
				Online:     true,
				DryRun:     ptrBool(false),
				Configured: true,
				StatusText: "运行中",
			},
		},
	}
	if m.scenario == "degraded" {
		plats["wechat"].summary.StatusText = "连接波动"
		plats["wechat"].summary.AlertReason = "存在发送状态未知的回复，请核查回执"
	}
	if bConn, ok := m.connectors["bilibili"]; ok && bConn.DryRun != nil {
		plats["bilibili"].summary.DryRun = ptrBool(*bConn.DryRun)
		if *bConn.DryRun {
			plats["bilibili"].summary.StatusText = "演练模式"
		}
	}
	if vConn, ok := m.connectors["v2ex"]; ok && vConn.DryRun != nil {
		plats["v2ex"].summary.DryRun = ptrBool(*vConn.DryRun)
		if *vConn.DryRun {
			plats["v2ex"].summary.StatusText = "演练模式"
		}
	}

	for _, t := range m.monitorTargets {
		acc, ok := plats[t.Platform]
		if !ok {
			acc = &platAcc{
				summary: PlatformSummary{
					Platform:   t.Platform,
					Label:      t.Platform,
					Online:     true,
					Configured: true,
					StatusText: "运行中",
				},
			}
			plats[t.Platform] = acc
		}
		acc.summary.TargetCount++
		if t.ScrapingEnabled && !t.Paused {
			acc.summary.ActiveTargetCount++
			kpi.ActiveTargets++
		}
		stats := t.StatsToday
		if rk == "all" {
			stats = t.StatsTotal
		} else if rk == "7d" {
			stats = MonitorTargetStats{
				Fetched:      t.StatsToday.Fetched * rangeMult,
				Useful:       t.StatsToday.Useful * rangeMult,
				Replied:      t.StatsToday.Replied * rangeMult,
				DryRun:       t.StatsToday.DryRun * rangeMult,
				Forwarded:    t.StatsToday.Forwarded * rangeMult,
				Failed:       t.StatsToday.Failed,
				LastActiveAt: t.StatsToday.LastActiveAt,
			}
		}
		acc.summary.Fetched += stats.Fetched
		acc.summary.Useful += stats.Useful
		acc.summary.Replied += stats.Replied
		acc.summary.DryRunCount += stats.DryRun
		if t.LastActiveAt != nil {
			if acc.summary.LastActiveAt == nil || t.LastActiveAt.After(*acc.summary.LastActiveAt) {
				ts := *t.LastActiveAt
				acc.summary.LastActiveAt = &ts
			}
		}
		kpi.FetchedCount += stats.Fetched
		kpi.UsefulCount += stats.Useful
		kpi.SentCount += stats.Replied
		kpi.DryRunCount += stats.DryRun
		kpi.ForwardedCount += stats.Forwarded
	}

	highlights := make([]MonitorItem, 0, 4)
	for _, it := range items {
		if it.Highlight {
			highlights = append(highlights, it)
		}
	}

	alerts := make([]MonitorAlert, 0, len(m.attention)+1)
	hasUnknownAlert := false
	for _, att := range m.attention {
		sev := "warn"
		title := "需关注事项"
		if att.Code == "delivery_unknown" {
			sev = "danger"
			title = "存在发送状态未知的回复"
			hasUnknownAlert = true
		}
		tk, tid := "", ""
		if att.Target != nil {
			tk = att.Target.Kind
			tid = att.Target.ID
		}
		alerts = append(alerts, MonitorAlert{
			ID:            att.ID,
			Code:          att.Code,
			Title:         title,
			Summary:       att.Summary,
			Severity:      sev,
			OccurredAt:    att.OccurredAt,
			TargetKind:    tk,
			TargetID:      tid,
			ContainerName: "产品体验交流群",
			Acknowledged:  att.Acknowledged,
			Revision:      att.Revision,
		})
	}
	if (m.scenario == "degraded" || m.scenario == "unknown-delivery") && !hasUnknownAlert {
		alerts = append(alerts, MonitorAlert{
			ID:            "alert-unknown-delivery-003",
			Code:          "delivery_unknown",
			Title:         "存在发送状态未知的回复",
			Summary:       "产品体验交流群的运行记录 run-demo-003 回执未确认（delivery=unknown），请先人工核对群消息后再决定是否补发。",
			Severity:      "danger",
			OccurredAt:    m.now.Add(-2 * time.Minute),
			TargetKind:    "run",
			TargetID:      "run-demo-003",
			ContainerName: "产品体验交流群",
			Acknowledged:  false,
			Revision:      "att-rev-unknown-003",
		})
	}
	for _, al := range alerts {
		if !al.Acknowledged {
			kpi.AlertCount++
		}
	}

	platformOrder := []string{"wechat", "bilibili", "v2ex"}
	platList := make([]PlatformSummary, 0, len(plats))
	for _, key := range platformOrder {
		if acc, ok := plats[key]; ok {
			platList = append(platList, acc.summary)
		}
	}

	recentLimit := 6
	if len(items) < recentLimit {
		recentLimit = len(items)
	}

	return MonitorOverview{
		Range:        rk,
		ObservedAt:   m.now,
		KPI:          kpi,
		Platforms:    platList,
		RecentItems:  items[:recentLimit],
		Highlights:   highlights,
		Alerts:       alerts,
		GlobalPaused: m.controls.Global.Paused,
	}, nil
}

func (m *MockClient) GetMonitorFeed(ctx context.Context, filter MonitorFeedFilter) (MonitorFeedPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rk := normalizeMonitorRange(filter.Range)
	all := m.monitorItemsForRangeLocked(rk)
	platFilter := strings.ToLower(strings.TrimSpace(filter.Platform))
	containerFilter := strings.TrimSpace(filter.ContainerID)
	catFilter := strings.ToLower(strings.TrimSpace(filter.Category))
	q := strings.ToLower(strings.TrimSpace(filter.Query))

	matched := make([]MonitorItem, 0, len(all))
	for _, it := range all {
		if platFilter != "" && strings.ToLower(it.Platform) != platFilter {
			continue
		}
		if containerFilter != "" && it.SourceContainerID != containerFilter && it.TargetContainerID != containerFilter {
			continue
		}
		if catFilter != "" && catFilter != "all" {
			switch catFilter {
			case "useful":
				if !it.Useful {
					continue
				}
			case "highlight":
				if !it.Highlight {
					continue
				}
			default:
				if strings.ToLower(it.Category) != catFilter {
					continue
				}
			}
		}
		if q != "" {
			haystack := strings.ToLower(it.ContainerName + " " + it.ReplyText + " " + it.Reason + " " + it.SourceContainerID)
			for _, msg := range it.Messages {
				haystack += " " + strings.ToLower(msg.SenderName+" "+msg.Content)
			}
			if !strings.Contains(haystack, q) {
				continue
			}
		}
		matched = append(matched, it)
	}

	total := len(matched)
	limit := filter.Limit
	if limit > 0 && len(matched) > limit {
		matched = matched[:limit]
	}
	return MonitorFeedPage{
		Items:      matched,
		Total:      total,
		Range:      rk,
		ObservedAt: m.now,
	}, nil
}

func (m *MockClient) GetMonitorTargets(ctx context.Context) (MonitorTargetsView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	targets := make([]MonitorTarget, len(m.monitorTargets))
	copy(targets, m.monitorTargets)
	search := make([]SearchTargetStatus, len(m.searchTargets))
	copy(search, m.searchTargets)
	fwds := make([]ForwardRule, len(m.forwardRules))
	copy(fwds, m.forwardRules)

	return MonitorTargetsView{
		Targets:       targets,
		SearchTargets: search,
		ForwardRules:  fwds,
		GlobalPaused:  m.controls.Global.Paused,
		ObservedAt:    m.now,
	}, nil
}

func (m *MockClient) ToggleMonitorTarget(ctx context.Context, input MonitorTargetToggleInput) (MonitorTargetToggleResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	action := strings.TrimSpace(input.Action)
	if action == "" {
		return MonitorTargetToggleResult{}, &APIError{Status: 400, Problem: &Problem{Code: "validation", Message: "action is required"}}
	}

	switch action {
	case "add_target":
		platform := strings.ToLower(strings.TrimSpace(input.Platform))
		cid := strings.TrimSpace(input.ContainerID)
		rawURL := strings.TrimSpace(input.URL)
		if cid == "" && rawURL != "" {
			cid, platform = deriveMockContainerFromURL(platform, rawURL)
		}
		if cid == "" {
			return MonitorTargetToggleResult{}, &APIError{Status: 400, Problem: &Problem{Code: "validation", Message: "container_id or url is required"}}
		}
		if platform == "" {
			platform = inferPlatformFromContainerID(cid)
		}
		for i := range m.monitorTargets {
			if m.monitorTargets[i].ContainerID == cid {
				cp := m.monitorTargets[i]
				return MonitorTargetToggleResult{
					OK: true, ContainerID: cid, Platform: cp.Platform, Action: action,
					Persisted: true, Summary: "目标已存在，无需重复添加", Target: &cp,
				}, nil
			}
		}
		name := strings.TrimSpace(input.Label)
		if name == "" {
			name = cid
		}
		dryRun := platform == "bilibili"
		if input.DryRun != nil {
			dryRun = *input.DryRun
		}
		nt := MonitorTarget{
			ContainerID:      cid,
			Platform:         platform,
			Name:             name,
			URL:              rawURL,
			Source:           "static",
			ScrapingEnabled:  true,
			AutoReplyEnabled: true,
			Paused:           false,
			DryRun:           dryRun,
			Rule: MonitorRuleSummary{
				TargetLabel:        name,
				Tone:               "自然简洁",
				MaxReplyRunes:      300,
				ReplyWindowSec:     60,
				MaxRepliesInWindow: 2,
			},
			CanToggleScrape: true,
			CanToggleReply:  true,
			CanDelete:       platform != "wechat",
		}
		m.monitorTargets = append(m.monitorTargets, nt)
		m.syncConnectorTargetLocked(platform, cid, name, rawURL, true, false)
		cp := nt
		return MonitorTargetToggleResult{
			OK: true, ContainerID: cid, Platform: platform, Action: action,
			Persisted: true, Summary: "已添加监控目标：" + name, Target: &cp,
		}, nil

	case "remove_target":
		cid := strings.TrimSpace(input.ContainerID)
		idx := -1
		for i := range m.monitorTargets {
			if m.monitorTargets[i].ContainerID == cid {
				idx = i
				break
			}
		}
		if idx < 0 {
			return MonitorTargetToggleResult{}, &APIError{Status: 404, Problem: &Problem{Code: "not_found", Message: "target not found"}}
		}
		removed := m.monitorTargets[idx]
		m.monitorTargets = append(m.monitorTargets[:idx], m.monitorTargets[idx+1:]...)
		m.syncConnectorTargetLocked(removed.Platform, cid, "", "", false, true)
		return MonitorTargetToggleResult{
			OK: true, ContainerID: cid, Platform: removed.Platform, Action: action,
			Persisted: true, Summary: "已移除监控目标：" + removed.Name,
		}, nil
	}

	// Mutations targeting an existing monitorTarget
	cid := strings.TrimSpace(input.ContainerID)
	idx := -1
	for i := range m.monitorTargets {
		if m.monitorTargets[i].ContainerID == cid {
			idx = i
			break
		}
	}
	if idx < 0 {
		return MonitorTargetToggleResult{}, &APIError{Status: 404, Problem: &Problem{Code: "not_found", Message: "target not found"}}
	}
	t := &m.monitorTargets[idx]
	summary := ""

	switch action {
	case "set_scrape":
		if input.Enabled == nil {
			return MonitorTargetToggleResult{}, &APIError{Status: 400, Problem: &Problem{Code: "validation", Message: "enabled is required"}}
		}
		t.ScrapingEnabled = *input.Enabled
		m.syncConnectorTargetLocked(t.Platform, t.ContainerID, t.Name, t.URL, *input.Enabled, false)
		if *input.Enabled {
			summary = "已开启抓取：" + t.Name
		} else {
			summary = "已停止抓取：" + t.Name
		}
	case "set_reply":
		if input.Enabled == nil {
			return MonitorTargetToggleResult{}, &APIError{Status: 400, Problem: &Problem{Code: "validation", Message: "enabled is required"}}
		}
		t.AutoReplyEnabled = *input.Enabled
		if *input.Enabled {
			summary = "已开启自动回复：" + t.Name
		} else {
			summary = "已暂停自动回复：" + t.Name
		}
	case "set_pause":
		if input.Enabled == nil {
			return MonitorTargetToggleResult{}, &APIError{Status: 400, Problem: &Problem{Code: "validation", Message: "enabled is required"}}
		}
		t.Paused = *input.Enabled
		if m.controls.Groups == nil {
			m.controls.Groups = map[string]ScopeControl{}
		}
		m.revNum++
		m.controls.Groups[t.ContainerID] = ScopeControl{
			Paused:    *input.Enabled,
			Revision:  fmt.Sprintf("ctl-rev-%d", m.revNum),
			Boundary:  m.seq,
			ChangedAt: m.now,
		}
		if *input.Enabled {
			summary = "已暂停目标处理：" + t.Name
		} else {
			summary = "已恢复目标处理：" + t.Name
		}
	case "set_dry_run":
		val := false
		if input.DryRun != nil {
			val = *input.DryRun
		} else if input.Enabled != nil {
			val = *input.Enabled
		} else {
			return MonitorTargetToggleResult{}, &APIError{Status: 400, Problem: &Problem{Code: "validation", Message: "dry_run is required"}}
		}
		t.DryRun = val
		if val {
			summary = "已切换为演练模式：" + t.Name
		} else {
			summary = "已切换为正式发送：" + t.Name
		}
	case "update_rule":
		applyRulePatch(&t.Rule, input.RulePatch)
		if t.Rule.TargetLabel != "" {
			t.Name = t.Rule.TargetLabel
		}
		summary = "已更新规则配置：" + t.Name
	default:
		return MonitorTargetToggleResult{}, &APIError{Status: 400, Problem: &Problem{Code: "validation", Message: "unsupported monitor target action: " + action}}
	}

	cp := *t
	return MonitorTargetToggleResult{
		OK:          true,
		ContainerID: cp.ContainerID,
		Platform:    cp.Platform,
		Action:      action,
		Persisted:   true,
		Summary:     summary,
		Target:      &cp,
	}, nil
}

func (m *MockClient) ControlConnectorTarget(ctx context.Context, platform string, input TargetControlRequest) (TargetControlResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	plat := strings.ToLower(strings.TrimSpace(platform))
	conn, ok := m.connectors[plat]
	if !ok {
		return TargetControlResponse{}, &APIError{Status: 400, Problem: &Problem{Code: "validation", Message: "Unknown connector platform"}}
	}
	if !conn.Configured || conn.State == "unsupported" || conn.State == "unreachable" {
		return TargetControlResponse{}, &APIError{Status: 503, Problem: &Problem{Code: "unavailable", Message: "Connector is not ready"}}
	}
	if !slices.Contains(conn.Controls, "targets") {
		return TargetControlResponse{}, &APIError{Status: 501, Problem: &Problem{Code: "unsupported", Message: "Connector does not support target controls"}}
	}

	action := strings.TrimSpace(input.Action)
	resp := TargetControlResponse{
		OK:          true,
		Platform:    plat,
		Action:      action,
		ContainerID: input.ContainerID,
		Persisted:   true,
		RequestID:   input.RequestID,
	}

	switch action {
	case "set_enabled":
		if input.ContainerID == "" || input.Enabled == nil {
			return TargetControlResponse{}, &APIError{Status: 400, Problem: &Problem{Code: "validation", Message: "container_id and enabled are required"}}
		}
		found := false
		for i := range conn.Targets {
			if conn.Targets[i].ContainerID == input.ContainerID {
				conn.Targets[i].Enabled = *input.Enabled
				found = true
				break
			}
		}
		if !found {
			return TargetControlResponse{}, &APIError{Status: 404, Problem: &Problem{Code: "not_found", Message: "target not found"}}
		}
		resp.Enabled = *input.Enabled
		for i := range m.monitorTargets {
			if m.monitorTargets[i].ContainerID == input.ContainerID {
				m.monitorTargets[i].ScrapingEnabled = *input.Enabled
			}
		}

	case "add":
		cid := strings.TrimSpace(input.ContainerID)
		rawURL := strings.TrimSpace(input.URL)
		if cid == "" && rawURL != "" {
			cid, _ = deriveMockContainerFromURL(plat, rawURL)
		}
		if cid == "" {
			return TargetControlResponse{}, &APIError{Status: 400, Problem: &Problem{Code: "validation", Message: "container_id or url is required"}}
		}
		label := strings.TrimSpace(input.Label)
		if label == "" {
			label = cid
		}
		exists := false
		for _, t := range conn.Targets {
			if t.ContainerID == cid {
				exists = true
				break
			}
		}
		if !exists {
			conn.Targets = append(conn.Targets, ConnectorTargetView{
				ContainerID: cid,
				Label:       ptrStr(label),
				URL:         ptrStr(rawURL),
				Source:      ptrStr("static"),
				Enabled:     true,
			})
			m.monitorTargets = append(m.monitorTargets, MonitorTarget{
				ContainerID:      cid,
				Platform:         plat,
				Name:             label,
				URL:              rawURL,
				Source:           "static",
				ScrapingEnabled:  true,
				AutoReplyEnabled: true,
				DryRun:           conn.DryRun != nil && *conn.DryRun,
				Rule:             MonitorRuleSummary{TargetLabel: label},
				CanToggleScrape:  true,
				CanToggleReply:   true,
				CanDelete:        true,
			})
		}
		resp.ContainerID = cid
		resp.Enabled = true

	case "remove":
		cid := strings.TrimSpace(input.ContainerID)
		idx := -1
		for i := range conn.Targets {
			if conn.Targets[i].ContainerID == cid {
				idx = i
				break
			}
		}
		if idx < 0 {
			return TargetControlResponse{}, &APIError{Status: 404, Problem: &Problem{Code: "not_found", Message: "target not found"}}
		}
		conn.Targets = append(conn.Targets[:idx], conn.Targets[idx+1:]...)
		for i := range m.monitorTargets {
			if m.monitorTargets[i].ContainerID == cid {
				m.monitorTargets = append(m.monitorTargets[:i], m.monitorTargets[i+1:]...)
				break
			}
		}
		resp.Enabled = false

	case "set_search_enabled":
		kw := strings.TrimSpace(input.Keyword)
		if kw == "" || input.Enabled == nil {
			return TargetControlResponse{}, &APIError{Status: 400, Problem: &Problem{Code: "validation", Message: "keyword and enabled are required"}}
		}
		found := false
		for i := range conn.SearchTargets {
			if conn.SearchTargets[i].Keyword == kw {
				conn.SearchTargets[i].Enabled = *input.Enabled
				found = true
			}
		}
		for i := range m.searchTargets {
			if m.searchTargets[i].Keyword == kw {
				m.searchTargets[i].Enabled = *input.Enabled
				found = true
			}
		}
		if !found {
			return TargetControlResponse{}, &APIError{Status: 404, Problem: &Problem{Code: "not_found", Message: "search keyword not found"}}
		}
		resp.Enabled = *input.Enabled

	default:
		return TargetControlResponse{}, &APIError{Status: 400, Problem: &Problem{Code: "validation", Message: "unsupported target action: " + action}}
	}

	m.connectors[plat] = conn
	resp.Targets = append([]ConnectorTargetView(nil), conn.Targets...)
	resp.SearchTargets = append([]SearchTargetStatus(nil), conn.SearchTargets...)
	return resp, nil
}

func (m *MockClient) GetExecutionSnapshot(ctx context.Context) (ExecutionSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneExecutionSnapshot(m.execSnapshot), nil
}

func (m *MockClient) PlanExecution(ctx context.Context, input ExecutionPlanInput) (ExecutionPlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if input.ExpectedRevision != "" && input.ExpectedRevision != m.execSnapshot.Revision {
		return ExecutionPlan{}, &APIError{
			Status: 409,
			Problem: &Problem{
				Code:            "conflict",
				Message:         "Execution configuration revision changed",
				CurrentRevision: m.execSnapshot.Revision,
				Retry:           "replan",
			},
		}
	}
	affected := diffExecutionGroups(m.execSnapshot.Config, input.Config)
	raw, _ := json.Marshal(input.Config)
	sum := sha256.Sum256(raw)
	effects := []string{}
	if len(affected) > 0 {
		effects = append(effects, fmt.Sprintf("将更新 %d 个群组的路由/策略配置", len(affected)))
	} else {
		effects = append(effects, "当前提交与生效配置一致")
	}
	return ExecutionPlan{
		ExpectedRevision: m.execSnapshot.Revision,
		ConfigDigest:     hex.EncodeToString(sum[:8]),
		AffectedGroups:   affected,
		Effects:          effects,
		Warnings:         []string{},
	}, nil
}

func (m *MockClient) ApplyExecution(ctx context.Context, input ExecutionApplyInput) (ExecutionApplyResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if input.RequestID != "" {
		if prev, ok := m.execAppliedReqs[input.RequestID]; ok {
			prev.Replayed = true
			return prev, nil
		}
	}
	if input.ExpectedRevision != "" && input.ExpectedRevision != m.execSnapshot.Revision {
		return ExecutionApplyResult{}, &APIError{
			Status: 409,
			Problem: &Problem{
				Code:            "conflict",
				Message:         "Execution configuration revision changed",
				CurrentRevision: m.execSnapshot.Revision,
				Retry:           "replan",
			},
		}
	}

	m.revNum++
	newRev := fmt.Sprintf("exec-rev-%d", m.revNum)
	m.execSnapshot = ExecutionSnapshot{
		Revision: newRev,
		Config:   cloneExecutionConfig(input.Config),
	}
	for gid, route := range m.execSnapshot.Config.Groups {
		m.routing[gid] = GroupRouting{
			GroupID:  gid,
			Revision: newRev,
			Routing:  route,
		}
	}
	res := ExecutionApplyResult{
		Snapshot:        cloneExecutionSnapshot(m.execSnapshot),
		AppliedRevision: newRev,
		Replayed:        false,
	}
	if input.RequestID != "" {
		m.execAppliedReqs[input.RequestID] = res
	}
	return res, nil
}

func (m *MockClient) ListAttention(ctx context.Context) (Envelope[AttentionList], error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	items := make([]AttentionItem, len(m.attention))
	copy(items, m.attention)
	return Envelope[AttentionList]{
		Data: AttentionList{
			Items:         items,
			RunsAvailable: true,
		},
		ObservedAt:   m.now,
		Source:       "trace_and_console_journal",
		Freshness:    "fresh",
		Completeness: "partial",
		Revision:     fmt.Sprintf("att-rev-%d", m.revNum),
	}, nil
}

func (m *MockClient) syncConnectorTargetLocked(platform, cid, label, rawURL string, enabled, remove bool) {
	conn, ok := m.connectors[platform]
	if !ok {
		return
	}
	idx := -1
	for i := range conn.Targets {
		if conn.Targets[i].ContainerID == cid {
			idx = i
			break
		}
	}
	if remove {
		if idx >= 0 {
			conn.Targets = append(conn.Targets[:idx], conn.Targets[idx+1:]...)
			m.connectors[platform] = conn
		}
		return
	}
	if idx >= 0 {
		conn.Targets[idx].Enabled = enabled
		if label != "" {
			conn.Targets[idx].Label = ptrStr(label)
		}
		if rawURL != "" {
			conn.Targets[idx].URL = ptrStr(rawURL)
		}
	} else {
		conn.Targets = append(conn.Targets, ConnectorTargetView{
			ContainerID: cid,
			Label:       ptrStr(label),
			URL:         ptrStr(rawURL),
			Source:      ptrStr("static"),
			Enabled:     enabled,
		})
	}
	m.connectors[platform] = conn
}

func deriveMockContainerFromURL(platform, rawURL string) (string, string) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", platform
	}
	host := strings.ToLower(u.Hostname())
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if strings.Contains(host, "bilibili.com") || platform == "bilibili" {
		for _, s := range segs {
			if strings.HasPrefix(s, "BV") {
				return "bilibili:" + s, "bilibili"
			}
		}
	}
	if strings.Contains(host, "v2ex.com") || platform == "v2ex" {
		for i, s := range segs {
			if s == "t" && i+1 < len(segs) && segs[i+1] != "" {
				return "v2ex:t-" + segs[i+1], "v2ex"
			}
		}
	}
	return "", platform
}

func inferPlatformFromContainerID(cid string) string {
	switch {
	case strings.HasPrefix(cid, "bilibili:"):
		return "bilibili"
	case strings.HasPrefix(cid, "v2ex:"):
		return "v2ex"
	case strings.HasPrefix(cid, "web:"):
		return "web"
	default:
		return "wechat"
	}
}

func applyRulePatch(rule *MonitorRuleSummary, patch map[string]any) {
	if rule == nil || len(patch) == 0 {
		return
	}
	if v, ok := patch["target_label"].(string); ok {
		rule.TargetLabel = strings.TrimSpace(v)
	}
	if v, ok := patch["mention_only"].(bool); ok {
		rule.MentionOnly = v
	}
	if v, ok := patch["tone"].(string); ok {
		rule.Tone = strings.TrimSpace(v)
	}
	if v, ok := patch["response_goal"].(string); ok {
		rule.ResponseGoal = strings.TrimSpace(v)
	}
	if v, ok := patch["scenario"].(string); ok {
		rule.Scenario = strings.TrimSpace(v)
	}
	if v, ok := patch["promo_shadow"].(bool); ok {
		rule.PromoShadow = v
	}
	if v, ok := asInt(patch["max_reply_runes"]); ok {
		rule.MaxReplyRunes = v
	}
	if v, ok := asInt(patch["reply_window_sec"]); ok {
		rule.ReplyWindowSec = v
	}
	if v, ok := asInt(patch["max_replies_in_window"]); ok {
		rule.MaxRepliesInWindow = v
	}
	if v, ok := asInt(patch["promo_daily_cap"]); ok {
		rule.PromoDailyCap = v
	}
	if v, ok := asStringSlice(patch["promo_keywords"]); ok {
		rule.PromoKeywords = v
	}
	if v, ok := asStringSlice(patch["keyword_blocklist"]); ok {
		rule.KeywordBlocklist = v
	}
	if v, ok := asStringSlice(patch["blocked_sender_ids"]); ok {
		rule.BlockedSenderIDs = v
	}
	if v, ok := asStringSlice(patch["skills"]); ok {
		rule.Skills = v
	}
	if v, ok := asStringSlice(patch["tools"]); ok {
		rule.Tools = v
	}
	if v, ok := asStringSlice(patch["knowledge_bases"]); ok {
		rule.KnowledgeBases = v
	}
}

func asInt(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	default:
		return 0, false
	}
}

func asStringSlice(raw any) ([]string, bool) {
	if raw == nil {
		return nil, false
	}
	switch v := raw.(type) {
	case []string:
		return append([]string(nil), v...), true
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			out = append(out, fmt.Sprint(item))
		}
		return out, true
	default:
		return nil, false
	}
}

func cloneExecutionConfig(cfg ExecutionConfig) ExecutionConfig {
	out := ExecutionConfig{
		SchemaVersion: cfg.SchemaVersion,
		Groups:        make(map[string]Routing, len(cfg.Groups)),
		Profiles:      make(map[string]string, len(cfg.Profiles)),
		Policies:      make(map[string]Policy, len(cfg.Policies)),
	}
	for k, v := range cfg.Groups {
		v.Fallbacks = append([]RouteAttempt(nil), v.Fallbacks...)
		out.Groups[k] = v
	}
	for k, v := range cfg.Profiles {
		out.Profiles[k] = v
	}
	for k, v := range cfg.Policies {
		caps := make(map[string]bool, len(v.Capabilities))
		for ck, cv := range v.Capabilities {
			caps[ck] = cv
		}
		v.Capabilities = caps
		out.Policies[k] = v
	}
	return out
}

func cloneExecutionSnapshot(s ExecutionSnapshot) ExecutionSnapshot {
	return ExecutionSnapshot{
		Revision: s.Revision,
		Config:   cloneExecutionConfig(s.Config),
	}
}

func diffExecutionGroups(before, after ExecutionConfig) []string {
	seen := map[string]struct{}{}
	for k := range before.Groups {
		seen[k] = struct{}{}
	}
	for k := range after.Groups {
		seen[k] = struct{}{}
	}
	var affected []string
	for k := range seen {
		bRaw, _ := json.Marshal(before.Groups[k])
		aRaw, _ := json.Marshal(after.Groups[k])
		if string(bRaw) != string(aRaw) {
			affected = append(affected, k)
		}
	}
	sort.Strings(affected)
	return affected
}

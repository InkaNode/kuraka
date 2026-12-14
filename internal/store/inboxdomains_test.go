package store

import "testing"

func TestInboxDomains(t *testing.T) {
	s := newTestStore(t)
	tenant := makeTenant(t, s, "Tenant")
	desk, err := s.CreateHelpdesk(testContext, Helpdesk{TenantID: tenant.ID, Kind: "libredesk", Name: "Desk",
		URL: "https://desk.example.com", APIKey: "key", APISecretEnc: "enc"})
	mustOK(t, err)
	other, err := s.CreateHelpdesk(testContext, Helpdesk{TenantID: tenant.ID, Kind: "libredesk", Name: "Other",
		URL: "https://other.example.com", APIKey: "key", APISecretEnc: "enc"})
	mustOK(t, err)
	zentauro := makeDomain(t, s, tenant.ID, "Zentauro.pe")
	inkanode := makeDomain(t, s, tenant.ID, "inkanode.com")

	_, err = s.CreateHelpdeskLink(testContext, HelpdeskLink{DomainID: zentauro.ID, AccountID: "a", HelpdeskID: desk.ID, InboxID: 1, AppPasswordID: "p"})
	mustOK(t, err)
	_, err = s.CreateLiveChat(testContext, LiveChat{DomainID: zentauro.ID, HelpdeskID: desk.ID, InboxID: 2, InboxUUID: "u", Name: "Chat", WebsiteURL: "https://zentauro.pe"})
	mustOK(t, err)
	_, err = s.CreateMetaChannel(testContext, MetaChannel{DomainID: inkanode.ID, HelpdeskID: desk.ID, Channel: "whatsapp", InboxID: 3, Name: "WA", VerifyToken: "t"})
	mustOK(t, err)
	_, err = s.CreateMetaChannel(testContext, MetaChannel{DomainID: inkanode.ID, HelpdeskID: desk.ID, Channel: "whatsapp", InboxID: 0, Name: "New", VerifyToken: "t"})
	mustOK(t, err)
	ri, err := s.ReserveRizamoInbox(testContext,
		RizamoAccount{DomainID: inkanode.ID, AccountID: "acc_1", ProfileID: "prof_1", Network: "instagram", Handle: "@h", Name: "N"},
		RizamoInbox{AccountID: "acc_1", DomainID: inkanode.ID, HelpdeskID: desk.ID, Kind: "comment", Name: "IG Comments", ProvisionID: "prov_1", BearerHash: "bh_1", WebhookSecretEnc: "ws_1"},
	)
	mustOK(t, err)
	mustOK(t, s.ActivateRizamoInbox(testContext, ri.ID, 4))
	_, err = s.CreateLiveChat(testContext, LiveChat{DomainID: inkanode.ID, HelpdeskID: other.ID, InboxID: 9, InboxUUID: "u2", Name: "Chat", WebsiteURL: "https://inkanode.com"})
	mustOK(t, err)

	got, err := s.InboxDomains(testContext, desk.ID)
	mustOK(t, err)
	mustEqual(t, got, map[int64]string{1: "zentauro.pe", 2: "zentauro.pe", 3: "inkanode.com", 4: "inkanode.com"})
}

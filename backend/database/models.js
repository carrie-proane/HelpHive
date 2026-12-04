const { DataTypes } = require("sequelize");
const TASK_STATUS = require("../domain/task-status");

function defineModels(sequelize, usePostGIS) {
  const LOCATION_DATA_TYPE = usePostGIS ? DataTypes.GEOGRAPHY("POINT", 4326) : DataTypes.JSONB;

  const User = sequelize.define(
    "User",
    {
      id: {
        type: DataTypes.STRING,
        primaryKey: true
      },
      name: {
        type: DataTypes.STRING,
        allowNull: false
      },
      email: {
        type: DataTypes.STRING,
        allowNull: false,
        unique: true
      },
      passwordHash: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "password_hash"
      },
      role: {
        type: DataTypes.STRING,
        allowNull: false
      },
      companyId: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "company_id"
      },
      trustScore: {
        type: DataTypes.FLOAT,
        allowNull: false,
        defaultValue: 0.5,
        field: "trust_score"
      },
      reportsTotal: {
        type: DataTypes.INTEGER,
        allowNull: false,
        defaultValue: 0,
        field: "reports_total"
      },
      reportsConfirmed: {
        type: DataTypes.INTEGER,
        allowNull: false,
        defaultValue: 0,
        field: "reports_confirmed"
      },
      points: {
        type: DataTypes.INTEGER,
        allowNull: false,
        defaultValue: 0
      },
      badges: {
        type: DataTypes.ARRAY(DataTypes.TEXT),
        allowNull: false,
        defaultValue: []
      }
    },
    {
      tableName: "users",
      timestamps: false
    }
  );

  const Volunteer = sequelize.define(
    "Volunteer",
    {
      id: {
        type: DataTypes.STRING,
        primaryKey: true
      },
      userId: {
        type: DataTypes.STRING,
        allowNull: false,
        unique: true,
        field: "user_id"
      },
      skills: {
        type: DataTypes.ARRAY(DataTypes.TEXT),
        allowNull: false,
        defaultValue: []
      },
      technicalSkills: {
        type: DataTypes.ARRAY(DataTypes.TEXT),
        allowNull: false,
        defaultValue: [],
        field: "technical_skills"
      },
      languages: {
        type: DataTypes.ARRAY(DataTypes.TEXT),
        allowNull: false,
        defaultValue: []
      },
      medicalTraining: {
        type: DataTypes.STRING,
        allowNull: false,
        defaultValue: "none",
        field: "medical_training"
      },
      communicationStyle: {
        type: DataTypes.STRING,
        allowNull: false,
        defaultValue: "community_bridge",
        field: "communication_style"
      },
      preferredCauses: {
        type: DataTypes.ARRAY(DataTypes.TEXT),
        allowNull: false,
        defaultValue: [],
        field: "preferred_causes"
      },
      availability: {
        type: DataTypes.STRING,
        allowNull: true,
        defaultValue: ""
      },
      baseLocation: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "base_location"
      },
      govIdLast4: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "gov_id_last4"
      },
      emergencyContactName: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "emergency_contact_name"
      },
      emergencyContactPhone: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "emergency_contact_phone"
      },
      vaccinationStatus: {
        type: DataTypes.STRING,
        allowNull: false,
        defaultValue: "unknown",
        field: "vaccination_status"
      },
      isAvailable: {
        type: DataTypes.BOOLEAN,
        allowNull: false,
        defaultValue: true,
        field: "is_available"
      },
      location: {
        type: LOCATION_DATA_TYPE,
        allowNull: true
      }
    },
    {
      tableName: "volunteers",
      timestamps: false
    }
  );

  const Company = sequelize.define(
    "Company",
    {
      id: {
        type: DataTypes.STRING,
        primaryKey: true
      },
      name: {
        type: DataTypes.STRING,
        allowNull: false
      },
      details: {
        type: DataTypes.TEXT,
        allowNull: true
      }
    },
    {
      tableName: "companies",
      timestamps: false
    }
  );

  const Task = sequelize.define(
    "Task",
    {
      id: {
        type: DataTypes.STRING,
        primaryKey: true
      },
      ngoId: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "ngo_id"
      },
      companyId: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "company_id"
      },
      title: {
        type: DataTypes.STRING,
        allowNull: false
      },
      type: {
        type: DataTypes.STRING,
        allowNull: false
      },
      severity: {
        type: DataTypes.STRING,
        allowNull: false
      },
      description: {
        type: DataTypes.TEXT,
        allowNull: false
      },
      source: {
        type: DataTypes.STRING,
        allowNull: true,
        defaultValue: "manual"
      },
      locationName: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "location_name"
      },
      requiredSkills: {
        type: DataTypes.ARRAY(DataTypes.TEXT),
        allowNull: false,
        defaultValue: [],
        field: "required_skills"
      },
      complementarySkills: {
        type: DataTypes.ARRAY(DataTypes.TEXT),
        allowNull: false,
        defaultValue: [],
        field: "complementary_skills"
      },
      preferredLanguages: {
        type: DataTypes.ARRAY(DataTypes.TEXT),
        allowNull: false,
        defaultValue: [],
        field: "preferred_languages"
      },
      preferredCommunicationStyles: {
        type: DataTypes.ARRAY(DataTypes.TEXT),
        allowNull: false,
        defaultValue: [],
        field: "preferred_communication_styles"
      },
      contextTags: {
        type: DataTypes.ARRAY(DataTypes.TEXT),
        allowNull: false,
        defaultValue: [],
        field: "context_tags"
      },
      minimumMedicalTraining: {
        type: DataTypes.STRING,
        allowNull: false,
        defaultValue: "none",
        field: "minimum_medical_training"
      },
      category: {
        type: DataTypes.STRING,
        allowNull: false,
        defaultValue: "operations"
      },
      timeWindows: {
        type: DataTypes.ARRAY(DataTypes.TEXT),
        allowNull: false,
        defaultValue: [],
        field: "time_windows"
      },
      peopleServed: {
        type: DataTypes.INTEGER,
        allowNull: false,
        defaultValue: 0,
        field: "people_served"
      },
      location: {
        type: LOCATION_DATA_TYPE,
        allowNull: true
      },
      isAssigned: {
        type: DataTypes.BOOLEAN,
        allowNull: false,
        defaultValue: false,
        field: "is_assigned"
      },
      status: {
        type: DataTypes.STRING,
        allowNull: false,
        defaultValue: TASK_STATUS.OPEN
      },
      completedAt: {
        type: DataTypes.DATE,
        allowNull: true,
        field: "completed_at"
      },
      rejectedAt: {
        type: DataTypes.DATE,
        allowNull: true,
        field: "rejected_at"
      },
      confirmationCount: {
        type: DataTypes.INTEGER,
        allowNull: false,
        defaultValue: 1,
        field: "confirmation_count"
      },
      gpsLat: {
        type: DataTypes.DOUBLE,
        allowNull: true,
        field: "gps_lat"
      },
      gpsLng: {
        type: DataTypes.DOUBLE,
        allowNull: true,
        field: "gps_lng"
      },
      reportedAt: {
        type: DataTypes.DATE,
        allowNull: false,
        defaultValue: DataTypes.NOW,
        field: "reported_at"
      },
      mediaUrl: {
        type: DataTypes.TEXT,
        allowNull: true,
        field: "media_url"
      },
      contentHash: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "content_hash"
      }
    },
    {
      tableName: "tasks",
      createdAt: "created_at",
      updatedAt: "updated_at"
    }
  );

  const TaskConfirmation = sequelize.define(
    "TaskConfirmation",
    {
      id: {
        type: DataTypes.INTEGER,
        primaryKey: true,
        autoIncrement: true
      },
      taskId: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "task_id"
      },
      reporterId: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "reporter_id"
      },
      gpsLat: {
        type: DataTypes.DOUBLE,
        allowNull: true,
        field: "gps_lat"
      },
      gpsLng: {
        type: DataTypes.DOUBLE,
        allowNull: true,
        field: "gps_lng"
      },
      reportedAt: {
        type: DataTypes.DATE,
        allowNull: false,
        defaultValue: DataTypes.NOW,
        field: "reported_at"
      }
    },
    {
      tableName: "task_confirmations",
      timestamps: false,
      indexes: [
        {
          unique: true,
          fields: ["task_id", "reporter_id"]
        }
      ]
    }
  );

  const Assignment = sequelize.define(
    "Assignment",
    {
      id: {
        type: DataTypes.STRING,
        primaryKey: true
      },
      taskId: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "task_id"
      },
      volunteerId: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "volunteer_id"
      },
      assignedAt: {
        type: DataTypes.DATE,
        allowNull: false,
        defaultValue: DataTypes.NOW,
        field: "assigned_at"
      },
      status: {
        type: DataTypes.STRING,
        allowNull: false,
        defaultValue: "pending"
      },
      matchScore: {
        type: DataTypes.DECIMAL(10, 3),
        allowNull: false,
        defaultValue: 0,
        field: "match_score"
      }
    },
    {
      tableName: "assignments",
      timestamps: false
    }
  );

  const DispatchOutcome = sequelize.define(
    "DispatchOutcome",
    {
      id: {
        type: DataTypes.STRING,
        primaryKey: true
      },
      taskId: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "task_id"
      },
      volunteerId: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "volunteer_id"
      },
      assignmentId: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "assignment_id"
      },
      outcome: {
        type: DataTypes.STRING,
        allowNull: false
      },
      notes: {
        type: DataTypes.TEXT,
        allowNull: true
      },
      correction: {
        type: DataTypes.JSONB,
        allowNull: false,
        defaultValue: {}
      }
    },
    {
      tableName: "dispatch_outcomes",
      createdAt: "created_at",
      updatedAt: false
    }
  );

  const Contribution = sequelize.define(
    "Contribution",
    {
      id: {
        type: DataTypes.STRING,
        primaryKey: true
      },
      companyId: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "company_id"
      },
      volunteerHours: {
        type: DataTypes.DECIMAL(12, 2),
        allowNull: false,
        field: "volunteer_hours"
      },
      funds: {
        type: DataTypes.DECIMAL(14, 2),
        allowNull: false
      },
      date: {
        type: DataTypes.DATE,
        allowNull: false
      }
    },
    {
      tableName: "contributions",
      timestamps: false
    }
  );

  const CSRReport = sequelize.define(
    "CSRReport",
    {
      id: {
        type: DataTypes.STRING,
        primaryKey: true
      },
      companyId: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "company_id"
      },
      filePath: {
        type: DataTypes.TEXT,
        allowNull: false,
        field: "file_path"
      },
      generatedAt: {
        type: DataTypes.DATE,
        allowNull: false,
        defaultValue: DataTypes.NOW,
        field: "generated_at"
      }
    },
    {
      tableName: "csr_reports",
      timestamps: false
    }
  );

  const Message = sequelize.define(
    "Message",
    {
      id: {
        type: DataTypes.STRING,
        primaryKey: true
      },
      phoneNumber: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "phone_number"
      },
      direction: {
        type: DataTypes.STRING,
        allowNull: false,
        defaultValue: "incoming"
      },
      fromUser: {
        type: DataTypes.TEXT,
        allowNull: false,
        field: "from_user"
      },
      body: {
        type: DataTypes.TEXT,
        allowNull: true
      },
      mediaUrl: {
        type: DataTypes.TEXT,
        allowNull: true,
        field: "media_url"
      },
      timestamp: {
        type: DataTypes.DATE,
        allowNull: false,
        defaultValue: DataTypes.NOW
      }
    },
    {
      tableName: "messages",
      timestamps: false
    }
  );

  const Review = sequelize.define(
    "Review",
    {
      id: {
        type: DataTypes.STRING,
        primaryKey: true
      },
      taskId: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "task_id"
      },
      source: {
        type: DataTypes.STRING,
        allowNull: false
      },
      rawText: {
        type: DataTypes.TEXT,
        allowNull: true,
        field: "raw_text"
      },
      confidence: {
        type: DataTypes.DECIMAL(5, 2),
        allowNull: false
      },
      status: {
        type: DataTypes.STRING,
        allowNull: false,
        defaultValue: "pending"
      },
      suggestedType: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "suggested_type"
      },
      suggestedSeverity: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "suggested_severity"
      },
      suggestedLocation: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "suggested_location"
      },
      correctedPayload: {
        type: DataTypes.JSONB,
        allowNull: true,
        field: "corrected_payload"
      }
    },
    {
      tableName: "reviews",
      createdAt: "created_at",
      updatedAt: "updated_at"
    }
  );

  const IntakeSession = sequelize.define(
    "IntakeSession",
    {
      id: {
        type: DataTypes.STRING,
        primaryKey: true
      },
      phoneNumber: {
        type: DataTypes.STRING,
        allowNull: false,
        unique: true,
        field: "phone_number"
      },
      step: {
        type: DataTypes.STRING,
        allowNull: false,
        defaultValue: "awaiting_location"
      },
      pendingPayload: {
        type: DataTypes.JSONB,
        allowNull: true,
        field: "pending_payload"
      },
      userId: {
        type: DataTypes.STRING,
        allowNull: true,
        field: "user_id"
      },
      lastInboundAt: {
        type: DataTypes.DATE,
        allowNull: false,
        defaultValue: DataTypes.NOW,
        field: "last_inbound_at"
      }
    },
    {
      tableName: "intake_sessions",
      timestamps: false
    }
  );

  const SOSAlert = sequelize.define(
    "SOSAlert",
    {
      id: {
        type: DataTypes.STRING,
        primaryKey: true
      },
      volunteerId: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "volunteer_id"
      },
      volunteerName: {
        type: DataTypes.STRING,
        allowNull: false,
        defaultValue: "Unknown",
        field: "volunteer_name"
      },
      latitude: {
        type: DataTypes.DOUBLE,
        allowNull: true
      },
      longitude: {
        type: DataTypes.DOUBLE,
        allowNull: true
      },
      status: {
        type: DataTypes.STRING,
        allowNull: false,
        defaultValue: "active"
      },
      resolvedAt: {
        type: DataTypes.DATE,
        allowNull: true,
        field: "resolved_at"
      }
    },
    {
      tableName: "sos_alerts",
      createdAt: "created_at",
      updatedAt: false
    }
  );

  const TaskFeedback = sequelize.define(
    "TaskFeedback",
    {
      id: {
        type: DataTypes.STRING,
        primaryKey: true
      },
      taskId: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "task_id"
      },
      volunteerId: {
        type: DataTypes.STRING,
        allowNull: false,
        field: "volunteer_id"
      },
      rating: {
        type: DataTypes.INTEGER,
        allowNull: false,
        defaultValue: 3
      },
      verified: {
        type: DataTypes.BOOLEAN,
        allowNull: false,
        defaultValue: true
      },
      comments: {
        type: DataTypes.TEXT,
        allowNull: true
      }
    },
    {
      tableName: "task_feedback",
      createdAt: "created_at",
      updatedAt: false
    }
  );

  User.hasOne(Volunteer, { foreignKey: "user_id", as: "volunteerProfile" });
  Volunteer.belongsTo(User, { foreignKey: "user_id", as: "user" });

  User.belongsTo(Company, { foreignKey: "company_id", as: "company" });
  Company.hasMany(User, { foreignKey: "company_id", as: "users" });

  Task.belongsTo(User, { foreignKey: "ngo_id", as: "ngo" });
  User.hasMany(Task, { foreignKey: "ngo_id", as: "ngoTasks" });

  Task.belongsTo(Company, { foreignKey: "company_id", as: "company" });
  Company.hasMany(Task, { foreignKey: "company_id", as: "tasks" });

  TaskConfirmation.belongsTo(Task, { foreignKey: "task_id", as: "task" });
  Task.hasMany(TaskConfirmation, { foreignKey: "task_id", as: "confirmations" });

  TaskConfirmation.belongsTo(User, { foreignKey: "reporter_id", as: "reporter" });
  User.hasMany(TaskConfirmation, { foreignKey: "reporter_id", as: "taskConfirmations" });

  Assignment.belongsTo(Task, { foreignKey: "task_id", as: "task" });
  Task.hasMany(Assignment, { foreignKey: "task_id", as: "assignments" });

  Assignment.belongsTo(Volunteer, { foreignKey: "volunteer_id", as: "volunteer" });
  Volunteer.hasMany(Assignment, { foreignKey: "volunteer_id", as: "assignments" });

  DispatchOutcome.belongsTo(Task, { foreignKey: "task_id", as: "task" });
  Task.hasMany(DispatchOutcome, { foreignKey: "task_id", as: "dispatchOutcomes" });

  DispatchOutcome.belongsTo(Volunteer, { foreignKey: "volunteer_id", as: "volunteer" });
  Volunteer.hasMany(DispatchOutcome, { foreignKey: "volunteer_id", as: "dispatchOutcomes" });

  DispatchOutcome.belongsTo(Assignment, { foreignKey: "assignment_id", as: "assignment" });
  Assignment.hasMany(DispatchOutcome, { foreignKey: "assignment_id", as: "outcomes" });

  Contribution.belongsTo(Company, { foreignKey: "company_id", as: "company" });
  Company.hasMany(Contribution, { foreignKey: "company_id", as: "contributions" });

  CSRReport.belongsTo(Company, { foreignKey: "company_id", as: "company" });
  Company.hasMany(CSRReport, { foreignKey: "company_id", as: "reports" });

  Review.belongsTo(Task, { foreignKey: "task_id", as: "task" });
  Task.hasMany(Review, { foreignKey: "task_id", as: "reviews" });

  SOSAlert.belongsTo(Volunteer, { foreignKey: "volunteer_id", as: "volunteer" });
  Volunteer.hasMany(SOSAlert, { foreignKey: "volunteer_id", as: "sosAlerts" });

  TaskFeedback.belongsTo(Task, { foreignKey: "task_id", as: "task" });
  Task.hasMany(TaskFeedback, { foreignKey: "task_id", as: "feedback" });

  TaskFeedback.belongsTo(Volunteer, { foreignKey: "volunteer_id", as: "volunteer" });
  Volunteer.hasMany(TaskFeedback, { foreignKey: "volunteer_id", as: "feedback" });

  return {
    User,
    Volunteer,
    Company,
    Task,
    TaskConfirmation,
    Assignment,
    DispatchOutcome,
    Contribution,
    CSRReport,
    Message,
    Review,
    IntakeSession,
    SOSAlert,
    TaskFeedback
  };
}

module.exports = defineModels;
